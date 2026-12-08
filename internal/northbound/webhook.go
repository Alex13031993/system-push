// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"pushservice/internal/productenrollment"
	"strconv"
	"strings"
	"time"
)

func seal(master []byte, aad string, plain []byte) ([]byte, error) {
	b, e := aes.NewCipher(master)
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(b)
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, g.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return g.Seal(nonce, nonce, plain, []byte(aad)), nil
}
func openSeal(master []byte, aad string, data []byte) ([]byte, error) {
	b, e := aes.NewCipher(master)
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(b)
	if e != nil {
		return nil, e
	}
	if len(data) < g.NonceSize() {
		return nil, errors.New("invalid encrypted secret")
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], []byte(aad))
}

type OutboundPolicy struct {
	dial     func(context.Context, string, string) (net.Conn, error)
	roots    *x509.CertPool
	Resolver interface {
		LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	}
}

var deniedPrefixes = []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"}

func PublicAddress(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, s := range deniedPrefixes {
		if netip.MustParsePrefix(s).Contains(a) {
			return false
		}
	}
	return true
}
func (p *OutboundPolicy) Resolve(ctx context.Context, endpoint string) ([]netip.Addr, error) {
	u, e := url.Parse(endpoint)
	if e != nil || !validHTTPS(endpoint) || (u.Port() != "" && u.Port() != "443") || strings.ContainsAny(u.Hostname(), "%\\\x00") || strings.HasSuffix(u.Hostname(), ".") {
		return nil, errors.New("destination denied")
	}
	if literal, e := netip.ParseAddr(u.Hostname()); e == nil {
		if !PublicAddress(literal) {
			return nil, errors.New("destination denied")
		}
		return []netip.Addr{literal}, nil
	}
	resolver := p.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ips, e := resolver.LookupNetIP(ctx, "ip", u.Hostname())
	if e != nil || len(ips) == 0 || len(ips) > 16 {
		return nil, errors.New("destination unavailable")
	}
	for _, a := range ips {
		if !PublicAddress(a) {
			return nil, errors.New("destination denied")
		}
	}
	return ips, nil
}
func (p *OutboundPolicy) Client(ctx context.Context, endpoint string) (*http.Client, error) {
	ips, e := p.Resolve(ctx, endpoint)
	if e != nil {
		return nil, e
	}
	u, _ := url.Parse(endpoint)
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, MaxConnsPerHost: 1, ResponseHeaderTimeout: 3 * time.Second, TLSHandshakeTimeout: 3 * time.Second, MaxResponseHeaderBytes: 16384, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname(), RootCAs: p.roots}}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, e := net.SplitHostPort(address)
		if e != nil || !strings.EqualFold(host, u.Hostname()) || port != "443" {
			return nil, errors.New("destination changed")
		}
		dial := p.dial
		if dial == nil {
			dial = (&net.Dialer{Timeout: 3 * time.Second}).DialContext
		}
		return dial(ctx, "tcp", net.JoinHostPort(ips[0].String(), "443"))
	}
	return &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
func (s *Store) event(ctx context.Context, tx pgx.Tx, project, app, message, key, kind string, _ int) error {
	id := productenrollment.NewID("evt")
	bodyMap := map[string]any{"event_id": id, "type": kind, "project_id": project, "application_id": app, "message_id": message, "observed_at": time.Now().UTC(), "attempt_count": 0, "app_ack": "unsupported", "observation": "durable_database_snapshot"}
	var accepted, due, expires time.Time
	var enqueued, prepared, first, last, ack *time.Time
	var actualAttempts int
	if e := tx.QueryRow(ctx, `SELECT n.accepted_at,n.not_before,n.expires_at,n.enqueued_at,n.preparation_observed_at,CASE WHEN d.attempt_count=1 THEN d.last_attempt_at END,d.last_attempt_at,d.acknowledged_at,COALESCE(d.attempt_count,0) FROM nb_messages n LEFT JOIN deliveries d ON d.message_id=n.id WHERE n.id=$1`, message).Scan(&accepted, &due, &expires, &enqueued, &prepared, &first, &last, &ack, &actualAttempts); e != nil {
		return e
	}
	// Keep attempts and timestamps from one DB snapshot. sent_at is preparation,
	// never successful write evidence. If the first observed count is already>1,
	// the exact first-write timestamp is unknown and remains absent.
	bodyMap["attempt_count"] = actualAttempts
	bodyMap["observed_at"] = time.Now().UTC()
	bodyMap["accepted_at"] = accepted
	bodyMap["scheduled_at"] = due
	bodyMap["expires_at"] = expires
	for k, v := range map[string]*time.Time{"enqueued_at": enqueued, "preparation_observed_at": prepared, "first_write_at": first, "last_write_at": last, "device_acknowledged_at": ack} {
		if v != nil {
			bodyMap[k] = v
		}
	}
	body, _ := json.Marshal(bodyMap)
	tag, e := tx.Exec(ctx, `INSERT INTO nb_events(id,project_id,application_id,message_id,event_key,body) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(message_id,event_key) DO NOTHING`, id, project, app, message, key, body)
	if e != nil || tag.RowsAffected() == 0 {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO nb_webhook_tasks(webhook_id,event_id) SELECT id,$1 FROM nb_webhooks WHERE project_id=$2 AND application_id=$3 AND active`, id, project, app)
	return e
}

type hookTask struct {
	ID                          int64
	Lease, URL, HookID, Project string
	Version, Attempt            int
	Cipher, Body                []byte
	Created                     time.Time
}

func (s *Store) claimHook(ctx context.Context) (hookTask, bool, error) {
	var t hookTask
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return t, false, e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `WITH exhausted AS(SELECT id FROM nb_webhook_tasks WHERE state='pending' AND (lease_until IS NULL OR lease_until<now()) AND (attempt_count>=5 OR created_at<now()-interval '24 hours') ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED) UPDATE nb_webhook_tasks t SET state='failed',last_error='retry_limit',lease_id=NULL,lease_until=NULL FROM exhausted x WHERE t.id=x.id`); e != nil {
		return t, false, e
	}
	e = tx.QueryRow(ctx, `SELECT t.id,w.id,w.project_id,w.url,w.secret_cipher,w.version,t.attempt_count,e.body,t.created_at FROM nb_webhook_tasks t JOIN nb_webhooks w ON w.id=t.webhook_id JOIN nb_events e ON e.id=t.event_id WHERE t.state='pending' AND t.attempt_count<5 AND t.available_at<=now() AND (t.lease_until IS NULL OR t.lease_until<now()) AND w.active ORDER BY t.id FOR UPDATE OF t SKIP LOCKED LIMIT 1`).Scan(&t.ID, &t.HookID, &t.Project, &t.URL, &t.Cipher, &t.Version, &t.Attempt, &t.Body, &t.Created)
	if errors.Is(e, pgx.ErrNoRows) {
		return t, false, nil
	}
	if e != nil {
		return t, false, e
	}
	t.Lease = productenrollment.NewID("lease")
	t.Attempt++
	_, e = tx.Exec(ctx, `UPDATE nb_webhook_tasks SET lease_id=$2,lease_until=now()+interval '30 seconds',attempt_count=attempt_count+1 WHERE id=$1`, t.ID, t.Lease)
	if e != nil {
		return t, false, e
	}
	return t, true, tx.Commit(ctx)
}
func (s *Store) finishHook(ctx context.Context, t hookTask, status string, retry time.Duration, reason string) error {
	_, e := s.Pool.Exec(ctx, `UPDATE nb_webhook_tasks SET state=$3,available_at=now()+$4::bigint*interval '1 millisecond',last_error=$5,lease_id=NULL,lease_until=NULL WHERE id=$1 AND lease_id=$2 AND state='pending'`, t.ID, t.Lease, status, retry.Milliseconds(), reason)
	return e
}
func (s *Store) deliverHook(ctx context.Context, t hookTask) error {
	if t.Attempt > 5 || time.Since(t.Created) > 24*time.Hour {
		return s.finishHook(ctx, t, "failed", 0, "retry_limit")
	}
	var active bool
	if e := s.Pool.QueryRow(ctx, `SELECT active AND version=$2 FROM nb_webhooks WHERE id=$1`, t.HookID, t.Version).Scan(&active); e != nil {
		return e
	}
	if !active {
		return s.finishHook(ctx, t, "pending", time.Second, "subscription_changed")
	}
	key, e := openSeal(s.MasterKey, t.Project+":"+t.HookID, t.Cipher)
	if e != nil {
		return s.finishHook(ctx, t, "failed", 0, "secret_unavailable")
	}
	client, e := s.Policy.Client(ctx, t.URL)
	code := 0
	delay := time.Duration(1<<min(t.Attempt, 8)) * time.Second
	if e == nil {
		defer client.CloseIdleConnections()
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(stamp + "."))
		mac.Write(t.Body)
		req, err := http.NewRequestWithContext(ctx, "POST", t.URL, bytes.NewReader(t.Body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-System-Push-Timestamp", stamp)
		req.Header.Set("X-System-Push-Signature", hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("X-System-Push-Key-Version", strconv.Itoa(t.Version))
		response, err := client.Do(req)
		if err == nil {
			code = response.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
			response.Body.Close()
			if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 {
				delay = time.Duration(min(seconds, 300)) * time.Second
			}
		}
	}
	state, reason := "pending", "transport_error"
	if code >= 200 && code < 300 {
		state = "delivered"
		reason = ""
	} else if code >= 300 && code < 500 && code != 408 && code != 429 {
		state = "failed"
		reason = "http_rejected"
	} else if code >= 500 || code == 408 || code == 429 {
		reason = "http_retryable"
	}
	if state == "pending" && t.Attempt >= 5 {
		state = "failed"
		reason = "retry_limit"
	}
	return s.finishHook(ctx, t, state, delay, reason)
}
func (s *Store) DrainWebhooks(ctx context.Context, limit int) error {
	if limit < 1 || limit > 20 {
		return fmt.Errorf("webhook batch bound")
	}
	jobs := make(chan hookTask, 4)
	errs := make(chan error, 4)
	var workers int
	for range 4 {
		workers++
		go func() {
			var first error
			for t := range jobs {
				attempt, cancel := context.WithTimeout(ctx, 6*time.Second)
				e := s.deliverHook(attempt, t)
				cancel()
				if e != nil && first == nil {
					first = e
				}
			}
			errs <- first
		}()
	}
	var claimErr error
	for range limit {
		t, ok, e := s.claimHook(ctx)
		if e != nil {
			claimErr = e
			break
		}
		if !ok {
			break
		}
		select {
		case jobs <- t:
		case <-ctx.Done():
			claimErr = ctx.Err()
		}
		if claimErr != nil {
			break
		}
	}
	close(jobs)
	for range workers {
		if e := <-errs; e != nil && claimErr == nil {
			claimErr = e
		}
	}
	return claimErr
}
