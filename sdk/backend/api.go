// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type APIConfig struct {
	Endpoint   string       `json:"endpoint"`
	Credential string       `json:"-"`
	HTTP       *http.Client `json:"-"`
	Timeout    time.Duration
	MaxRetries int
}
type API struct {
	endpoint   *url.URL
	credential string
	client     http.Client
	timeout    time.Duration
	retries    int
}
type APIError struct {
	HTTPStatus int    `json:"-"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable"`
	RequestID  string `json:"request_id"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("System Push %s (HTTP%d, request %s)", e.Code, e.HTTPStatus, e.RequestID)
}
func NewAPI(c APIConfig) (*API, error) {
	u, e := url.Parse(c.Endpoint)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return nil, errors.New("HTTPS origin required")
	}
	if len(c.Credential) < 32 || len(c.Credential) > 8192 || strings.ContainsAny(c.Credential, "\r\n") {
		return nil, errors.New("service credential required")
	}
	if c.MaxRetries < 0 || c.MaxRetries > 3 {
		return nil, errors.New("retry bound0..3")
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	if timeout < time.Millisecond || timeout > time.Minute {
		return nil, errors.New("timeout bound1ms..1min")
	}
	client := http.Client{}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if transport, ok := client.Transport.(*http.Transport); ok && transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		return nil, errors.New("TLS verification required")
	}
	return &API{u, c.Credential, client, timeout, c.MaxRetries}, nil
}
func NewServiceCredential() (token, tokenHash string, e error) {
	raw := make([]byte, 32)
	if _, e = rand.Read(raw); e != nil {
		return
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	tokenHash = hex.EncodeToString(sum[:])
	return
}
func NewWebhookSecret() (string, error) {
	raw := make([]byte, 32)
	if _, e := rand.Read(raw); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
func NewIdempotencyKey() (string, error) {
	raw := make([]byte, 16)
	if _, e := rand.Read(raw); e != nil {
		return "", e
	}
	return "op_" + hex.EncodeToString(raw), nil
}
func (a *API) request(ctx context.Context, method, path, key string, input, output any) error {
	if method != "GET" && key == "" {
		return errors.New("persist an idempotency key before mutation")
	}
	raw, e := json.Marshal(input)
	if e != nil {
		return e
	}
	if input == nil {
		raw = nil
	}
	if len(raw) > 65536 {
		return errors.New("request body64KiB bound")
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	var last error
	for attempt := 0; attempt <= a.retries; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * 100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		u := *a.endpoint
		parsed, e := url.Parse(path)
		if e != nil || parsed.IsAbs() || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/v4/") {
			return errors.New("invalid resource path")
		}
		u.Path = parsed.Path
		u.RawPath = parsed.RawPath
		u.RawQuery = parsed.RawQuery
		r, e := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(raw))
		if e != nil {
			return e
		}
		r.Header.Set("Authorization", "Bearer "+a.credential)
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		response, e := a.client.Do(r)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = errors.New("System Push transport result uncertain; reconcile with the same idempotency key")
			continue
		}
		body, e := io.ReadAll(io.LimitReader(response.Body, 1048577))
		response.Body.Close()
		if e != nil || len(body) > 1048576 {
			last = errors.New("bounded response unavailable; reconcile operation")
			continue
		}
		if response.StatusCode >= 200 && response.StatusCode < 300 {
			if output != nil {
				if e = json.Unmarshal(body, output); e != nil {
					return errors.New("invalid System Push response")
				}
			}
			return nil
		}
		var envelope struct {
			Error APIError `json:"error"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Error.Code == "" {
			return &APIError{HTTPStatus: response.StatusCode, Code: "INVALID_ERROR_RESPONSE", RequestID: response.Header.Get("X-Request-ID")}
		}
		envelope.Error.HTTPStatus = response.StatusCode
		last = &envelope.Error
		if !envelope.Error.Retryable || (response.StatusCode != 429 && response.StatusCode < 500) {
			return last
		}
		if seconds, e := strconv.Atoi(response.Header.Get("Retry-After")); e == nil && seconds > 0 {
			wait := time.Duration(min(seconds, 5)) * time.Second
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return last
}
func projectPath(project string) string { return "/v4/projects/" + url.PathEscape(project) }
func listPath(path string, o ListOptions) string {
	v := url.Values{}
	if o.Limit != 0 {
		v.Set("limit", strconv.Itoa(o.Limit))
	}
	for k, x := range map[string]string{"cursor": o.Cursor, "application_id": o.ApplicationID, "status": o.Status, "message_id": o.MessageID} {
		if x != "" {
			v.Set(k, x)
		}
	}
	if len(v) > 0 {
		return path + "?" + v.Encode()
	}
	return path
}
func (a *API) CreateProject(ctx context.Context, r ProjectCreate, key string) (Project, error) {
	var out Project
	e := a.request(ctx, "POST", "/v4/projects", key, r, &out)
	return out, e
}
func (a *API) GetProject(ctx context.Context, p string) (Project, error) {
	var out Project
	e := a.request(ctx, "GET", projectPath(p), "", nil, &out)
	return out, e
}
func (a *API) ListProjects(ctx context.Context, o ListOptions) (Page[Project], error) {
	var out Page[Project]
	e := a.request(ctx, "GET", listPath("/v4/projects", o), "", nil, &out)
	return out, e
}
func (a *API) SetProject(ctx context.Context, p string, r ProjectSettings, key string) (ProjectSettings, error) {
	var out ProjectSettings
	e := a.request(ctx, "PUT", projectPath(p), key, r, &out)
	return out, e
}
func (a *API) CreateApplication(ctx context.Context, p string, r ApplicationCreate, key string) (Application, error) {
	var out Application
	e := a.request(ctx, "POST", projectPath(p)+"/applications", key, r, &out)
	return out, e
}
func (a *API) GetApplication(ctx context.Context, p, id string) (Application, error) {
	var out Application
	e := a.request(ctx, "GET", projectPath(p)+"/applications/"+url.PathEscape(id), "", nil, &out)
	return out, e
}
func (a *API) ListApplications(ctx context.Context, p string, o ListOptions) (Page[Application], error) {
	var out Page[Application]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/applications", o), "", nil, &out)
	return out, e
}
func (a *API) SetApplicationStatus(ctx context.Context, p, id, status, key string) (Application, error) {
	var out Application
	e := a.request(ctx, "PUT", projectPath(p)+"/applications/"+url.PathEscape(id), key, map[string]string{"status": status}, &out)
	return out, e
}
func (a *API) Configuration(ctx context.Context, p, id string) (PublicConfig, error) {
	var out PublicConfig
	e := a.request(ctx, "GET", projectPath(p)+"/applications/"+url.PathEscape(id)+"/config", "", nil, &out)
	return out, e
}
func (a *API) CreateCredential(ctx context.Context, p string, r CredentialRequest, key string) (Credential, error) {
	var out Credential
	e := a.request(ctx, "POST", projectPath(p)+"/credentials", key, r, &out)
	return out, e
}
func (a *API) ListCredentials(ctx context.Context, p string, o ListOptions) (Page[Credential], error) {
	var out Page[Credential]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/credentials", o), "", nil, &out)
	return out, e
}
func (a *API) RotateCredential(ctx context.Context, p, id, tokenHash, key string) (Credential, error) {
	var out Credential
	e := a.request(ctx, "POST", projectPath(p)+"/credentials/"+url.PathEscape(id)+"/rotate", key, map[string]string{"token_sha256": tokenHash}, &out)
	return out, e
}
func (a *API) RevokeCredential(ctx context.Context, p, id, key string) error {
	return a.request(ctx, "DELETE", projectPath(p)+"/credentials/"+url.PathEscape(id), key, nil, nil)
}
func (a *API) SendMessage(ctx context.Context, p string, r SendRequest, key string) (SendResult, error) {
	var out SendResult
	e := a.request(ctx, "POST", projectPath(p)+"/messages", key, r, &out)
	return out, e
}
func (a *API) SendBatch(ctx context.Context, p string, r BatchRequest, key string) (SendResult, error) {
	var out SendResult
	e := a.request(ctx, "POST", projectPath(p)+"/messages:batch", key, r, &out)
	return out, e
}
func (a *API) MessageStatus(ctx context.Context, p, id string) (DeliveryStatus, error) {
	var out DeliveryStatus
	e := a.request(ctx, "GET", projectPath(p)+"/messages/"+url.PathEscape(id), "", nil, &out)
	return out, e
}
func (a *API) ListMessages(ctx context.Context, p string, o ListOptions) (Page[DeliveryStatus], error) {
	var out Page[DeliveryStatus]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/messages", o), "", nil, &out)
	return out, e
}
func (a *API) CancelMessage(ctx context.Context, p, id, key string) error {
	return a.request(ctx, "DELETE", projectPath(p)+"/messages/"+url.PathEscape(id), key, nil, nil)
}
func (a *API) Operation(ctx context.Context, p, id string) (Operation, error) {
	var out Operation
	e := a.request(ctx, "GET", projectPath(p)+"/operations/"+url.PathEscape(id), "", nil, &out)
	return out, e
}
func (a *API) GetInstallation(ctx context.Context, p, id string) (Installation, error) {
	var out Installation
	e := a.request(ctx, "GET", projectPath(p)+"/installations/"+url.PathEscape(id), "", nil, &out)
	return out, e
}
func (a *API) ListInstallations(ctx context.Context, p string, o ListOptions) (Page[Installation], error) {
	var out Page[Installation]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/installations", o), "", nil, &out)
	return out, e
}
func (a *API) RevokeInstallation(ctx context.Context, p, id, key string) error {
	return a.request(ctx, "DELETE", projectPath(p)+"/installations/"+url.PathEscape(id), key, nil, nil)
}
func collection(group bool) string {
	if group {
		return "groups"
	}
	return "topics"
}
func (a *API) CreateTopic(ctx context.Context, p string, r TopicRequest, group bool, key string) (Topic, error) {
	var out Topic
	e := a.request(ctx, "POST", projectPath(p)+"/"+collection(group), key, r, &out)
	return out, e
}
func (a *API) ListTopics(ctx context.Context, p string, group bool, o ListOptions) (Page[Topic], error) {
	var out Page[Topic]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/"+collection(group), o), "", nil, &out)
	return out, e
}
func (a *API) DeleteTopic(ctx context.Context, p, id string, group bool, key string) error {
	return a.request(ctx, "DELETE", projectPath(p)+"/"+collection(group)+"/"+url.PathEscape(id), key, nil, nil)
}
func (a *API) ChangeMembers(ctx context.Context, p, id string, ids []string, group, remove bool, key string) error {
	method := "PUT"
	if remove {
		method = "DELETE"
	}
	return a.request(ctx, method, projectPath(p)+"/"+collection(group)+"/"+url.PathEscape(id)+"/members", key, map[string]any{"installation_ids": ids}, nil)
}
func (a *API) ListMembers(ctx context.Context, p, id string, group bool, o ListOptions) (Page[Installation], error) {
	var out Page[Installation]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/"+collection(group)+"/"+url.PathEscape(id)+"/members", o), "", nil, &out)
	return out, e
}
func (a *API) CreateWebhook(ctx context.Context, p string, r WebhookRequest, key string) (Webhook, error) {
	var out Webhook
	e := a.request(ctx, "POST", projectPath(p)+"/webhooks", key, r, &out)
	return out, e
}
func (a *API) UpdateWebhook(ctx context.Context, p, id string, r WebhookRequest, key string) (Webhook, error) {
	var out Webhook
	e := a.request(ctx, "PUT", projectPath(p)+"/webhooks/"+url.PathEscape(id), key, r, &out)
	return out, e
}
func (a *API) ListWebhooks(ctx context.Context, p string, o ListOptions) (Page[Webhook], error) {
	var out Page[Webhook]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/webhooks", o), "", nil, &out)
	return out, e
}
func (a *API) DeleteWebhook(ctx context.Context, p, id, key string) error {
	return a.request(ctx, "DELETE", projectPath(p)+"/webhooks/"+url.PathEscape(id), key, nil, nil)
}
func (a *API) WebhookDeliveries(ctx context.Context, p, id string, o ListOptions) (Page[WebhookDelivery], error) {
	var out Page[WebhookDelivery]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/webhooks/"+url.PathEscape(id)+"/deliveries", o), "", nil, &out)
	return out, e
}
func (a *API) Events(ctx context.Context, p string, o ListOptions) (Page[Event], error) {
	var out Page[Event]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/events", o), "", nil, &out)
	return out, e
}

func (a *API) RotateGrantIssuer(ctx context.Context, p, publicKey, key string) error {
	return a.request(ctx, "POST", projectPath(p)+"/grant-issuer", key, map[string]string{"public_key": publicKey}, nil)
}

func (c APIConfig) String() string   { return "SystemPush APIConfig{credential:REDACTED}" }
func (c APIConfig) GoString() string { return c.String() }

func (a *API) SetConfiguration(ctx context.Context, p, id, grantEndpoint, key string) error {
	return a.request(ctx, "PUT", projectPath(p)+"/applications/"+url.PathEscape(id)+"/config", key, map[string]string{"grant_endpoint": grantEndpoint}, nil)
}

func (a *API) Audit(ctx context.Context, p string, o ListOptions) (Page[AuditRecord], error) {
	var out Page[AuditRecord]
	e := a.request(ctx, "GET", listPath(projectPath(p)+"/audit", o), "", nil, &out)
	return out, e
}
