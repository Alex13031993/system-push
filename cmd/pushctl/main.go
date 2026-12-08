// SPDX-License-Identifier: Apache-2.0

// pushctl provisions product metadata and produces public application configuration.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pushservice/internal/northbound"
	"pushservice/internal/productenrollment"
	"pushservice/sdk/backend"
)

func save(path string, data []byte, mode os.FileMode) error {
	if !filepath.IsAbs(path) {
		return errors.New("output path must be absolute")
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if e != nil {
		return e
	}
	defer f.Close()
	if _, e = f.Write(data); e != nil {
		return e
	}
	return f.Sync()
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: pushctl project-create|application-create|config|credential-create|authority-change|grant|openapi|reference-init")
	}
	f := flag.NewFlagSet(os.Args[1], flag.ContinueOnError)
	endpoint := f.String("endpoint", "", "trusted server HTTPS origin")
	project := f.String("project", "", "project ID")
	app := f.String("application", "", "application ID")
	pkg := f.String("package", "", "Android package")
	cert := f.String("certificate", "", "SHA256 certificate lowercase hex")
	provider := f.String("provider", "", "platform trusted provider ID")
	enroll := f.String("grant-endpoint", "", "application backend HTTPS endpoint")
	out := f.String("out", "", "absolute output path, exclusive create")
	keypath := f.String("issuer-key", "", "issuer key path (backend only)")
	capability := f.String("capability", "message.send", "message.send|message.read")
	idempotency := f.String("idempotency-key", "", "stable key for a synthetic send")
	kind := f.String("kind", "", "installation|application|device|issuer")
	target := f.String("id", "", "exact target ID")
	public := f.String("public-key-file", "", "public SPKI base64 file for issuer rotation")
	request := f.String("request", "", "JSON grant request path")
	if e := f.Parse(os.Args[2:]); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := backend.Client{Endpoint: *endpoint, Credential: os.Getenv("SYSTEM_PUSH_ADMIN_TOKEN")}
	switch os.Args[1] {
	case "openapi":
		raw, e := json.MarshalIndent(northbound.Specification(), "", "  ")
		if e != nil {
			return e
		}
		return save(*out, append(raw, '\n'), 0644)
	case "reference-init":
		if !filepath.IsAbs(*out) {
			return errors.New("absolute new private directory required")
		}
		if e := os.Mkdir(*out, 0700); e != nil {
			return e
		}
		issuer, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return e
		}
		der, e := x509.MarshalPKCS8PrivateKey(issuer)
		if e != nil {
			return e
		}
		if e = save(filepath.Join(*out, "issuer.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); e != nil {
			return e
		}
		for _, name := range []string{"admin-token", "service-token", "app-session-token", "webhook-secret", "webhook-master-key"} {
			raw := make([]byte, 32)
			if _, e = rand.Read(raw); e != nil {
				return e
			}
			value := base64.RawURLEncoding.EncodeToString(raw)
			if name == "webhook-master-key" {
				value = base64.StdEncoding.EncodeToString(raw)
			}
			if e = save(filepath.Join(*out, name), []byte(value+"\n"), 0600); e != nil {
				return e
			}
		}
		fmt.Println("Private reference inputs created; existing files are never overwritten. Values not printed.")
		return nil
	case "project-create":
		if len(client.Credential) < 32 {
			return errors.New("SYSTEM_PUSH_ADMIN_TOKEN is required, never place it in command arguments")
		}
		if *keypath == "" {
			return errors.New("--issuer-key absolute exclusive output required")
		}
		var key *ecdsa.PrivateKey
		info, e := os.Stat(*keypath)
		if e == nil {
			if info.Mode().Perm()&0077 != 0 {
				return errors.New("existing issuer key must be private mode0600")
			}
			raw, err := os.ReadFile(*keypath)
			if err != nil {
				return err
			}
			block, _ := pem.Decode(raw)
			if block == nil {
				return errors.New("invalid retained issuer key")
			}
			key, e = backend.ParseIssuerKey(block.Bytes)
			if e != nil {
				return e
			}
		} else if errors.Is(e, os.ErrNotExist) {
			key, e = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if e != nil {
				return e
			}
			der, err := x509.MarshalPKCS8PrivateKey(key)
			if err != nil {
				return err
			}
			if e = save(*keypath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); e != nil {
				return e
			}
		} else {
			return e
		}

		pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
		if e = client.Post(ctx, "/v3/admin/projects", map[string]string{"project_id": *project, "grant_public_key": base64.StdEncoding.EncodeToString(pub)}, nil); e != nil {
			return errors.New("project creation incomplete; issuer key retained for reconciliation; no secret printed")
		}
		fmt.Println("Project created; private issuer key retained at supplied backend-only path")
	case "application-create":
		if len(client.Credential) < 32 {
			return errors.New("SYSTEM_PUSH_ADMIN_TOKEN required")
		}
		return client.Post(ctx, "/v3/admin/applications", map[string]string{"project_id": *project, "application_id": *app, "package_name": *pkg, "signing_cert_sha256": *cert, "provider_id": *provider}, nil)
	case "config":
		var c productenrollment.Config
		c.Version = 1
		c.Project.ID = *project
		c.Application.ID = *app
		c.Application.Package = *pkg
		c.Application.Certificate = *cert
		c.Service.Provider = *provider
		c.Service.APIVersion = 2
		c.Enrollment.Endpoint = *enroll
		c.Policy.Allowed = []string{"native"}
		c.Policy.Preferred = "native"
		if e := c.Validate(); e != nil {
			return e
		}
		raw, _ := json.MarshalIndent(c, "", "  ")
		return save(*out, append(raw, '\n'), 0644)
	case "credential-create", "credential-revoke":
		if len(client.Credential) < 32 {
			return errors.New("SYSTEM_PUSH_ADMIN_TOKEN required")
		}
		if os.Args[1] == "credential-revoke" {
			raw, e := os.ReadFile(*out)
			if e != nil {
				return e
			}
			token := strings.TrimSpace(string(raw))
			if len(token) < 32 {
				return errors.New("invalid credential file")
			}
			sum := sha256.Sum256([]byte(token))
			return client.Post(ctx, "/v3/admin/credentials", map[string]any{"project_id": *project, "token_sha256": hex.EncodeToString(sum[:]), "capability": *capability, "revoke": true}, nil)
		}
		var token string
		if info, e := os.Stat(*out); e == nil {
			if info.Mode().Perm()&0077 != 0 {
				return errors.New("credential file must have private permissions")
			}
			raw, e := os.ReadFile(*out)
			if e != nil {
				return e
			}
			token = strings.TrimSpace(string(raw))
			if len(token) != 43 {
				return errors.New("invalid retained credential")
			}
		} else if errors.Is(e, os.ErrNotExist) {
			b := make([]byte, 32)
			if _, e = rand.Read(b); e != nil {
				return e
			}
			token = base64.RawURLEncoding.EncodeToString(b)
			if e = save(*out, []byte(token+"\n"), 0600); e != nil {
				return e
			}
		} else {
			return e
		}
		h := sha256.Sum256([]byte(token))

		return client.Post(ctx, "/v3/admin/credentials", map[string]any{"project_id": *project, "token_sha256": hex.EncodeToString(h[:]), "capability": *capability, "revoke": false}, nil)
	case "send":
		client.Credential = os.Getenv("SYSTEM_PUSH_SERVICE_TOKEN")
		if len(client.Credential) < 32 {
			return errors.New("SYSTEM_PUSH_SERVICE_TOKEN required")
		}
		raw, e := os.ReadFile(*request)
		if e != nil {
			return e
		}
		if len(raw) > 16384 {
			return errors.New("request bound")
		}
		var input map[string]any
		if e = json.Unmarshal(raw, &input); e != nil {
			return e
		}
		var result map[string]any
		if e = client.Send(ctx, input, &result, *idempotency); e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "authority-change":
		if len(client.Credential) < 32 {
			return errors.New("SYSTEM_PUSH_ADMIN_TOKEN required")
		}
		key := ""
		if *kind == "issuer" {
			b, e := os.ReadFile(*public)
			if e != nil {
				return e
			}
			key = strings.TrimSpace(string(b))
		}
		return client.Post(ctx, "/v3/admin/authority", map[string]string{"project_id": *project, "kind": *kind, "id": *target, "public_key": key}, nil)
	case "grant":
		raw, e := os.ReadFile(*keypath)
		if e != nil {
			return e
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return errors.New("invalid private issuer key")
		}
		key, e := backend.ParseIssuerKey(block.Bytes)
		if e != nil {
			return e
		}
		raw, e = os.ReadFile(*request)
		if e != nil {
			return e
		}
		var req backend.GrantRequest
		if e = json.Unmarshal(raw, &req); e != nil {
			return e
		}
		grant, e := (backend.GrantIssuer{ProjectID: *project, ApplicationID: *app, ProviderID: *provider, Key: key}).Issue(req, time.Now())
		if e != nil {
			return e
		}
		encoded, _ := json.Marshal(grant)
		return save(*out, encoded, 0600)
	default:
		return errors.New("unknown command")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", e)
		os.Exit(1)
	}
}
