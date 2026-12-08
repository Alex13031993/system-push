// reference-backend integrates a pre-authorized laboratory app session with System Push.
// Replace the session authorizer with the application's own IAM for a real deployment.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"pushservice/internal/referencebackend"
	"pushservice/sdk/backend"
	"strings"
	"syscall"
	"time"
)

func privateFile(name string) ([]byte, error) {
	path := os.Getenv(name)
	if !filepath.IsAbs(path) {
		return nil, errors.New(name + ": absolute private file required")
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 65536 {
		return nil, errors.New(name + ": private regular file required")
	}
	raw, e := os.ReadFile(path)
	if len(raw) > 65536 {
		return nil, errors.New(name + ": file bound")
	}
	return raw, e
}
func run() error {
	bootstrap := flag.Bool("bootstrap", false, "idempotently create catalog and scoped credential from private local files")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	issuerPEM, e := privateFile("REF_ISSUER_KEY_FILE")
	if e != nil {
		return e
	}
	block, _ := pem.Decode(issuerPEM)
	if block == nil {
		return errors.New("issuer PKCS8 PEM required")
	}
	issuer, e := backend.ParseIssuerKey(block.Bytes)
	if e != nil {
		return e
	}
	session, e := privateFile("REF_APP_SESSION_TOKEN_FILE")
	if e != nil {
		return e
	}
	token, e := privateFile("REF_SERVICE_TOKEN_FILE")
	if e != nil {
		return e
	}
	project, app := os.Getenv("REF_PROJECT_ID"), os.Getenv("REF_APPLICATION_ID")
	if project == "" || app == "" || len(strings.TrimSpace(string(session))) < 32 {
		return errors.New("project/application/session configuration required")
	}
	api, e := backend.NewAPI(backend.APIConfig{Endpoint: os.Getenv("REF_SYSTEM_PUSH_ORIGIN"), Credential: strings.TrimSpace(string(token)), MaxRetries: 2})
	if e != nil {
		return e
	}
	if *bootstrap {
		admin, e := privateFile("REF_ADMIN_TOKEN_FILE")
		if e != nil {
			return e
		}
		management, e := backend.NewAPI(backend.APIConfig{Endpoint: os.Getenv("REF_SYSTEM_PUSH_ORIGIN"), Credential: strings.TrimSpace(string(admin)), MaxRetries: 2})
		if e != nil {
			return e
		}
		pub, _ := x509.MarshalPKIXPublicKey(&issuer.PublicKey)
		if _, e = management.CreateProject(ctx, backend.ProjectCreate{ProjectID: project, GrantPublicKey: base64.StdEncoding.EncodeToString(pub)}, "reference_project"); e != nil {
			return e
		}
		if _, e = management.CreateApplication(ctx, project, backend.ApplicationCreate{ID: app, Package: os.Getenv("REF_PACKAGE_NAME"), Certificate: os.Getenv("REF_SIGNING_CERT_SHA256"), Provider: "native-default", GrantEndpoint: os.Getenv("REF_PUBLIC_GRANT_URL")}, "reference_application"); e != nil {
			return e
		}
		digest := backendTokenHash(strings.TrimSpace(string(token)))
		if _, e = management.CreateCredential(ctx, project, backend.CredentialRequest{ApplicationID: app, TokenHash: digest, Capabilities: []string{"message.send", "message.read", "application.read", "installation.read", "topic.read", "topic.manage", "webhook.read", "webhook.manage", "event.read"}}, "reference_service_credential"); e != nil {
			return e
		}
	}
	secretRaw, e := privateFile("REF_WEBHOOK_SECRET_FILE")
	if e != nil {
		return e
	}
	secret, e := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(secretRaw)))
	if e != nil || len(secret) != 32 {
		return errors.New("webhook secret requires32 bytes base64url")
	}
	if *bootstrap && os.Getenv("REF_WEBHOOK_URL") != "" {
		if _, e = api.CreateWebhook(ctx, project, backend.WebhookRequest{ApplicationID: app, URL: os.Getenv("REF_WEBHOOK_URL"), Secret: strings.TrimSpace(string(secretRaw))}, "reference_webhook"); e != nil {
			return e
		}
	}
	inbox, e := referencebackend.OpenInbox(os.Getenv("REF_EVENT_INBOX"), 4096)
	if e != nil {
		return e
	}
	config, e := api.Configuration(ctx, project, app)
	if e != nil {
		return e
	}
	if out := os.Getenv("REF_PUBLIC_CONFIG_OUT"); out != "" {
		if !filepath.IsAbs(out) {
			return errors.New("absolute public config output required")
		}
		data, _ := json.MarshalIndent(config, "", "  ")
		f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if e != nil {
			return e
		}
		_, e = f.Write(data)
		if e == nil {
			e = f.Sync()
		}
		f.Close()
		if e != nil {
			return e
		}
	}
	h := &referencebackend.Handler{API: api, ProjectID: project, ApplicationID: app, SessionToken: strings.TrimSpace(string(session)), Issuer: backend.GrantIssuer{ProjectID: project, ApplicationID: app, ProviderID: "native-default", Key: issuer}, WebhookSecret: secret, Inbox: inbox}
	addr := os.Getenv("REF_HTTP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9443"
	}
	keyPath := os.Getenv("REF_TLS_KEY")
	if info, e := os.Stat(keyPath); e != nil || info.Mode().Perm()&0077 != 0 {
		return errors.New("private TLS key file required")
	}
	server := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(shutdown)
	}()
	e = server.ListenAndServeTLS(os.Getenv("REF_TLS_CERT"), keyPath)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}
func main() {
	if e := run(); e != nil {
		log.Print("reference backend stopped: configuration/operation unavailable; no secrets logged")
		os.Exit(1)
	}
}

func backendTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
