// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/base64"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"pushservice/internal/northbound"
	"strconv"
	"strings"
	"syscall"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/delivery"
	"pushservice/internal/deviceauth"
	"pushservice/internal/devicegateway"
	"pushservice/internal/httpapi"
	"pushservice/internal/memory"
	"pushservice/internal/natstransport"
	"pushservice/internal/postgres"
	"pushservice/internal/presence"
	"pushservice/internal/productenrollment"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
		if os.Getenv("PRODUCT_ENROLLMENT_ENABLED") == "true" {
			addr = "127.0.0.1:8080"
		}
	}

	var repository core.Repository
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Print("DATABASE_URL is not set; using volatile in-memory repository")
		repository = memory.NewRepository()
	} else {
		postgresRepository, err := postgres.Open(ctx, databaseURL)
		if err != nil {
			log.Fatal(err)
		}
		defer postgresRepository.Close()
		repository = postgresRepository
	}
	service := core.NewService(repository)
	installationRegistry := devicegateway.NewRegistry()
	deviceRegistry := devicegateway.NewRegistry()
	var deliveryEvents devicegateway.DeliveryEvents
	if persistentEvents, ok := repository.(devicegateway.DeliveryEvents); ok {
		deliveryEvents = persistentEvents
	}
	deviceRepository, ok := repository.(core.DeviceRepository)
	if !ok {
		log.Fatal("configured repository does not support device identity")
	}
	var deviceDeliveryEvents devicegateway.DeviceDeliveryEvents
	if persistentEvents, ok := repository.(devicegateway.DeviceDeliveryEvents); ok {
		deviceDeliveryEvents = persistentEvents
	}
	gatewayID := os.Getenv("GATEWAY_ID")
	if gatewayID == "" {
		var err error
		gatewayID, err = os.Hostname()
		if err != nil {
			log.Fatal(err)
		}
	}

	deviceDeliveryEvents = newDropFirstDeviceAckEvents(
		deviceDeliveryEvents,
		gatewayID,
		os.Getenv("M2_ACK_DROP_GATEWAY_ID"),
		os.Getenv("M2_ACK_DROP_INSTALLATION_ID"),
		os.Getenv("M2_ACK_DROP_MESSAGE_ID"),
	)
	presenceTTL := 45 * time.Second
	if configured := os.Getenv("GATEWAY_PRESENCE_TTL"); configured != "" {
		parsed, err := time.ParseDuration(configured)
		if err != nil || parsed <= 0 {
			log.Fatal("GATEWAY_PRESENCE_TTL must be a positive Go duration")
		}
		presenceTTL = parsed
	}
	if os.Getenv("NORTHBOUND_ENABLED") == "true" && os.Getenv("PRODUCT_ENROLLMENT_ENABLED") != "true" {
		log.Fatal("Northbound requires product enrollment")
	}
	router := http.NewServeMux()
	if os.Getenv("PRODUCT_ENROLLMENT_ENABLED") == "true" {
		persistent, ok := repository.(*postgres.Repository)
		admin := secretSetting("PRODUCT_ADMIN_TOKEN")
		if !ok || len(admin) < 32 {
			log.Fatal("product enrollment requires PostgreSQL and a configured admin credential")
		}
		product := &productenrollment.Handler{Store: &productenrollment.Store{Pool: persistent.ProductPool()}, Messages: service, AdminToken: admin}
		if os.Getenv("NORTHBOUND_ENABLED") == "true" {
			key, e := base64.StdEncoding.DecodeString(secretSetting("NORTHBOUND_WEBHOOK_MASTER_KEY"))
			if e != nil || len(key) != 32 {
				log.Fatal("Northbound requires a private 32-byte webhook master key")
			}
			nb := &northbound.Store{Pool: persistent.ProductPool(), MasterKey: key, Policy: &northbound.OutboundPolicy{}}
			product.Store.CheckProject = nb.ProjectAllowed
			product.Store.InstallationLimit = 1000
			product.Store.RegistrationLimit = 10000
			router.Handle("/v4/", &northbound.Handler{Store: nb, AdminToken: admin, Enrollment: product})
			go nb.Run(ctx, func(error) {
				if ctx.Err() == nil {
					log.Print("northbound worker: operation unavailable; retry bounded")
				}
			})
		}
		router.Handle("/v3/", product)
		router.Handle("/", product.ProtectLegacy(httpapi.New(service)))
	} else {
		router.Handle("/", httpapi.New(service))
	}
	v1Handler := devicegateway.New(
		deviceauth.New(repository, 30*time.Second), installationRegistry, deliveryEvents,
	)
	installationWriteStore, hasInstallationWriteStore := repository.(devicegateway.InstallationWriteStore)
	if hasInstallationWriteStore {
		v1Handler.ConfigureInstallationWriteStore(installationWriteStore)
	}
	router.Handle("/v1/device/connect", v1Handler)
	v2Authenticator := deviceauth.NewDeviceAuthenticator(deviceRepository, 30*time.Second)
	v2Handler := devicegateway.NewV2(v2Authenticator, deviceRegistry, deviceDeliveryEvents)
	distributedPresence, hasDistributedPresence := repository.(presence.Store)
	if hasDistributedPresence {
		v2Handler = devicegateway.NewV2Distributed(
			v2Authenticator, deviceRegistry, deviceDeliveryEvents,
			distributedPresence, gatewayID, presenceTTL,
		)
	}
	deviceWriteStore, hasDeviceWriteStore := repository.(devicegateway.DeviceWriteStore)
	if hasDeviceWriteStore {
		v2Handler.ConfigureDeviceWriteStore(deviceWriteStore)
	}
	heartbeatMin := durationEnvironment("PUSH_HEARTBEAT_MIN", 30*time.Second)
	heartbeatRecommended := durationEnvironment("PUSH_HEARTBEAT_RECOMMENDED", 5*time.Minute)
	heartbeatMax := durationEnvironment("PUSH_HEARTBEAT_MAX", 30*time.Minute)
	heartbeatPolicyVersion := integerEnvironment("PUSH_HEARTBEAT_POLICY_VERSION", 1)
	if err := v2Handler.ConfigureHeartbeat(
		heartbeatMin, heartbeatRecommended, heartbeatMax, heartbeatPolicyVersion,
	); err != nil {
		log.Fatal(err)
	}
	router.Handle("/v2/device/connect", v2Handler)
	router.Handle("/metrics", v2Handler.MetricsHandler())
	server := &http.Server{Addr: addr, Handler: router, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 16384, IdleTimeout: 30 * time.Second}

	var deliveryTransport *natstransport.Transport
	var deliveryConsumer *natstransport.Consumer
	var gatewayRouter *natstransport.GatewayRouter
	if natsURL := os.Getenv("NATS_URL"); natsURL != "" {
		if !hasInstallationWriteStore {
			log.Fatal("configured repository does not support installation-writer validation")
		}
		if !hasDeviceWriteStore {
			log.Fatal("configured repository does not support owning-writer validation")
		}
		deliveryStore, ok := repository.(delivery.DualStore)
		if !ok {
			log.Fatal("configured repository does not support dual-protocol persistent delivery")
		}
		if !hasDistributedPresence {
			log.Fatal("configured repository does not support distributed presence")
		}
		openedTransport, err := natstransport.Open(natsURL)
		if err != nil {
			log.Fatal(err)
		}
		deliveryTransport = openedTransport
		defer func() {
			if err := deliveryTransport.Close(); err != nil {
				log.Printf("close delivery NATS transport: %v", err)
			}
		}()
		if err := deliveryTransport.EnsureStream(ctx); err != nil {
			log.Fatal(err)
		}
		dispatcher := delivery.NewDistributedDispatcher(
			gatewayID, deliveryStore, distributedPresence,
			installationRegistry, deviceRegistry, deliveryTransport,
		)
		startedRouter, err := deliveryTransport.StartGatewayRouter(ctx, gatewayID, dispatcher)
		if err != nil {
			log.Fatal(err)
		}
		gatewayRouter = startedRouter
		defer func() {
			if err := gatewayRouter.Stop(); err != nil {
				log.Printf("stop gateway router: %v", err)
			}
		}()
		startedConsumer, err := deliveryTransport.StartDeliveryConsumer(ctx, dispatcher)
		if err != nil {
			log.Fatal(err)
		}
		deliveryConsumer = startedConsumer
		defer deliveryConsumer.Stop()
	} else {
		log.Print("NATS_URL is not set; device delivery consumer is disabled")
	}

	log.Printf("push API listening on %s", addr)
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("HTTP server failed: %v", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown failed: %v", err)
	}
}

func durationEnvironment(name string, fallback time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		log.Fatalf("%s must be a positive Go duration", name)
	}
	return parsed
}

func integerEnvironment(name string, fallback int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		log.Fatalf("%s must be a positive integer", name)
	}
	return parsed
}

// Secret files avoid placing private values in process arguments or shell history.
func secretSetting(name string) string {
	file := os.Getenv(name + "_FILE")
	value := os.Getenv(name)
	if file == "" {
		return value
	}
	if value != "" || !filepath.IsAbs(file) {
		log.Fatal("secret configuration must select one private source")
	}
	info, e := os.Lstat(file)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		log.Fatal("private regular secret file required")
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		log.Fatal("secret file unavailable")
	}
	return strings.TrimSpace(string(raw))
}
