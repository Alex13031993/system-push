// SPDX-License-Identifier: Apache-2.0

// Package backend is the application-backend side of System Push enrollment.
// Private issuer keys and scoped service credentials stay on the application backend.
package backend

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

type GrantRequest struct {
	RequestID string `json:"request_id"`
	Digest    string `json:"request_digest"`
}
type Grant struct {
	Version       int    `json:"version"`
	ProjectID     string `json:"project_id"`
	ApplicationID string `json:"application_id"`
	Audience      string `json:"audience"`
	RequestID     string `json:"request_id"`
	Digest        string `json:"request_digest"`
	ID            string `json:"grant_id"`
	NotBefore     int64  `json:"not_before"`
	ExpiresAt     int64  `json:"expires_at"`
}
type SignedGrant struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}
type GrantIssuer struct {
	ProjectID, ApplicationID, ProviderID string
	Key                                  *ecdsa.PrivateKey `json:"-"`
}

// Issue must be called only after the application's own user/installation authorization.
// A public config file is never sufficient authorization for this operation.
func (g GrantIssuer) Issue(r GrantRequest, now time.Time) (SignedGrant, error) {
	if g.Key == nil || g.Key.Curve == nil || g.Key.Curve.Params().Name != "P-256" || len(r.Digest) != 64 || len(r.RequestID) < 8 || len(r.RequestID) > 128 {
		return SignedGrant{}, errors.New("invalid enrollment request")
	}
	if _, e := hex.DecodeString(r.Digest); e != nil {
		return SignedGrant{}, e
	}
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return SignedGrant{}, e
	}
	v := Grant{1, g.ProjectID, g.ApplicationID, g.ProviderID, r.RequestID, r.Digest, "grt_" + hex.EncodeToString(b), now.Unix() - 5, now.Unix() + 120}
	raw, e := json.Marshal(v)
	if e != nil {
		return SignedGrant{}, e
	}
	h := sha256.Sum256(append([]byte("SystemPush enrollment grant v1\x00"), raw...))
	sig, e := ecdsa.SignASN1(rand.Reader, g.Key, h[:])
	if e != nil {
		return SignedGrant{}, e
	}
	return SignedGrant{base64.RawURLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(sig)}, nil
}
func ParseIssuerKey(der []byte) (*ecdsa.PrivateKey, error) {
	k, e := x509.ParsePKCS8PrivateKey(der)
	if e != nil {
		return nil, e
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve.Params().Name != "P-256" {
		return nil, errors.New("issuer requires P-256")
	}
	return ec, nil
}

type Client struct {
	Endpoint   string       `json:"endpoint"`
	Credential string       `json:"-"`
	HTTP       *http.Client `json:"-"`
}

func (c Client) Post(ctx context.Context, path string, in, out any) error {
	return c.post(ctx, path, in, out, "")
}

// Send uses the scoped message.send credential; retry with the same idempotency key.
func (c Client) Send(ctx context.Context, in, out any, idempotencyKey string) error {
	if idempotencyKey == "" || len(idempotencyKey) > 256 {
		return errors.New("bounded idempotency key required")
	}
	return c.post(ctx, "/v3/messages", in, out, idempotencyKey)
}
func (c Client) post(ctx context.Context, path string, in, out any, idempotencyKey string) error {
	u, e := url.Parse(c.Endpoint)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" {
		return errors.New("trusted HTTPS endpoint required")
	}
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	body, e := json.Marshal(in)
	if e != nil {
		return e
	}
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if e != nil {
		return e
	}
	r.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		r.Header.Set("Idempotency-Key", idempotencyKey)
	}
	r.Header.Set("Authorization", "Bearer "+c.Credential)
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	bounded := *client
	if bounded.Timeout == 0 || bounded.Timeout > 10*time.Second {
		bounded.Timeout = 10 * time.Second
	}
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := bounded.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if e != nil || len(raw) > 65536 {
		return errors.New("invalid server response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("system push request rejected")
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// PublicKeyBase64 returns the application's grant-issuer verifier, not a device key.
func (g GrantIssuer) PublicKeyBase64() (string, error) {
	if g.Key == nil || g.Key.Curve == nil || g.Key.Curve.Params().Name != "P-256" {
		return "", errors.New("issuer requires P-256")
	}
	raw, e := x509.MarshalPKIXPublicKey(&g.Key.PublicKey)
	return base64.StdEncoding.EncodeToString(raw), e
}

func (c Client) String() string        { return "SystemPush Client{credential:REDACTED}" }
func (c Client) GoString() string      { return c.String() }
func (g GrantIssuer) String() string   { return "SystemPush GrantIssuer{key:REDACTED}" }
func (g GrantIssuer) GoString() string { return g.String() }
