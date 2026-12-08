// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"pushservice/internal/natstransport"
	"pushservice/internal/outbox"
	"pushservice/internal/postgres"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	databaseURL := requiredEnvironment("DATABASE_URL")
	natsURL := environment("NATS_URL", "nats://127.0.0.1:4222")
	pollInterval := environmentDuration("OUTBOX_POLL_INTERVAL", 250*time.Millisecond)
	ackTimeout := environmentDuration("DEVICE_ACK_TIMEOUT", 30*time.Second)
	ackRetryInterval := environmentDuration("DEVICE_ACK_RETRY_INTERVAL", 5*time.Second)
	ackRetryBatch := environmentInt("DEVICE_ACK_RETRY_BATCH", 100)
	workerID := environment("WORKER_ID", defaultWorkerID())

	repository, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer repository.Close()

	transport, err := natstransport.Open(natsURL)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if err := transport.Close(); err != nil {
			log.Printf("close NATS transport: %v", err)
		}
	}()
	if err := transport.EnsureStream(ctx); err != nil {
		log.Fatal(err)
	}

	dispatcher := outbox.NewDispatcher(repository, transport, workerID)

	go runAckRetryLoop(
		ctx,
		repository,
		ackTimeout,
		ackRetryInterval,
		ackRetryBatch,
	)

	log.Printf(
		"outbox worker %s started; device ACK timeout=%s retry_interval=%s retry_batch=%d",
		workerID,
		ackTimeout,
		ackRetryInterval,
		ackRetryBatch,
	)

	for ctx.Err() == nil {
		published, err := dispatcher.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("outbox batch failed: %v", err)
		}
		if published > 0 {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(pollInterval):
		}
	}
}

func runAckRetryLoop(
	ctx context.Context,
	repository *postgres.Repository,
	ackTimeout time.Duration,
	interval time.Duration,
	batch int,
) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			result, err := repository.RequeueAckTimedOut(
				ctx,
				ackTimeout,
				batch,
			)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("device ACK retry scan failed: %v", err)
				}
				continue
			}
			if result.Requeued > 0 || result.Expired > 0 {
				log.Printf(
					"device ACK retry scan: requeued=%d expired=%d",
					result.Requeued,
					result.Expired,
				)
			}
		}
	}
}

func requiredEnvironment(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}

func environment(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func environmentDuration(name string, fallback time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		log.Fatalf("%s must be a positive Go duration", name)
	}
	return duration
}

func environmentInt(name string, fallback int) int {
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

func defaultWorkerID() string {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	return hostname + "-" + strconv.Itoa(os.Getpid())
}
