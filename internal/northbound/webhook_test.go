// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"pushservice/sdk/backend"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fixedResolver struct {
	mu  sync.Mutex
	ips []netip.Addr
}

func (r *fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]netip.Addr{}, r.ips...), nil
}
func (r *fixedResolver) set(ips ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ips = nil
	for _, ip := range ips {
		r.ips = append(r.ips, netip.MustParseAddr(ip))
	}
}
func TestOutboundPolicyAndSecretEncryption(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "224.0.0.1", "192.0.2.1", "::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "64:ff9b::a00:1", "2002:7f00:1::", "2001:db8::1"} {
		if PublicAddress(netip.MustParseAddr(address)) {
			t.Fatal("unsafe egress", address)
		}
	}
	for _, address := range []string{"8.8.8.8", "1.1.1.1", "2606:4700:4700::1111"} {
		if !PublicAddress(netip.MustParseAddr(address)) {
			t.Fatal("public denied", address)
		}
	}
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	policy := &OutboundPolicy{Resolver: resolver}
	for _, endpoint := range []string{"http://hooks.example", "https://user:secret@hooks.example", "https://hooks.example:8443/hook", "https://hooks.example/x?token=sensitive", "https://127.0.0.1"} {
		if _, e := policy.Resolve(context.Background(), endpoint); e == nil {
			t.Fatal("URL allowed", endpoint)
		}
	}
	if _, e := policy.Resolve(context.Background(), "https://hooks.example/hook"); e != nil {
		t.Fatal(e)
	}
	resolver.set("8.8.8.8", "127.0.0.1")
	if _, e := policy.Resolve(context.Background(), "https://hooks.example/hook"); e == nil {
		t.Fatal("mixed DNS/rebind allowed")
	}
	master := bytes.Repeat([]byte{1}, 32)
	plain := bytes.Repeat([]byte{2}, 32)
	cipher, e := seal(master, "scope", plain)
	if e != nil || bytes.Equal(cipher, plain) {
		t.Fatal(e)
	}
	out, e := openSeal(master, "scope", cipher)
	if e != nil || !bytes.Equal(out, plain) {
		t.Fatal(e)
	}
	if _, e = openSeal(master, "other", cipher); e == nil {
		t.Fatal("AAD not enforced")
	}
	cipher[len(cipher)-1] ^= 1
	if _, e = openSeal(master, "scope", cipher); e == nil {
		t.Fatal("tampering accepted")
	}
}
func localHookTLS(t *testing.T, handler http.Handler) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "hooks.example"}, DNSNames: []string{"hooks.example"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, roots
}
func TestWebhookLifecycleActualTLSRetryDedupeAndRevocation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	secret := bytes.Repeat([]byte{4}, 32)
	var calls atomic.Int32
	var successes atomic.Int32
	var mu sync.Mutex
	seen := map[string]bool{}
	destination, roots := localHookTLS(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 65537))
		event, e := backend.VerifyWebhook(secret, r.Header, body, time.Now())
		if e != nil || event.ApplicationID != f.app {
			t.Errorf("signature/scope %v", e)
			w.WriteHeader(401)
			return
		}
		number := calls.Add(1)
		if number == 1 {
			w.WriteHeader(503)
			return
		}
		mu.Lock()
		if !seen[event.ID] {
			seen[event.ID] = true
			successes.Add(1)
		}
		mu.Unlock()
		w.WriteHeader(204)
	}))
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	var dials atomic.Int32
	f.store.Policy = &OutboundPolicy{Resolver: resolver, roots: roots, dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "8.8.8.8:443" {
			t.Errorf("unvalidated IP dial %s", address)
		}
		dials.Add(1)
		return (&net.Dialer{}).DialContext(ctx, "tcp", destination.Listener.Addr().String())
	}}
	api, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	hook, e := api.CreateWebhook(ctx, f.project, backend.WebhookRequest{ApplicationID: f.app, URL: "https://hooks.example/hook", Secret: base64.RawURLEncoding.EncodeToString(secret)}, "hook")
	if e != nil {
		t.Fatal(e)
	}
	result, e := api.SendMessage(ctx, f.project, f.message(), "webhook_message")
	if e != nil {
		t.Fatal(e)
	}
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 2 {
		t.Fatal("expected accepted/prepared with one retryable failure", calls.Load())
	}
	var pending int
	var delay float64
	if e = f.pool.QueryRow(ctx, `SELECT count(*),COALESCE(max(extract(epoch FROM(available_at-created_at))),0) FROM nb_webhook_tasks WHERE state='pending'`).Scan(&pending, &delay); e != nil || pending != 1 || delay < 1 {
		t.Fatal(pending, delay, e)
	}
	// Move only the disposable test clock boundary; production backoff is unchanged.
	f.pool.Exec(ctx, `UPDATE nb_webhook_tasks SET available_at=now()-interval '1 second' WHERE state='pending'`)
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}
	if calls.Load() != 3 || successes.Load() != 2 {
		t.Fatal("retry event dedup", calls.Load(), successes.Load())
	}
	deliveries, e := api.WebhookDeliveries(ctx, f.project, hook.ID, backend.ListOptions{})
	if e != nil || len(deliveries.Items) != 2 {
		t.Fatal(deliveries, e)
	}
	for _, v := range deliveries.Items {
		if v.State != "delivered" {
			t.Fatal(v)
		}
	}
	// DNS re-evaluation rejects rebinding before any further connection.
	_, e = api.SendMessage(ctx, f.project, f.message(), "rebind_message")
	if e != nil {
		t.Fatal(e)
	}
	resolver.set("127.0.0.1")
	prior := dials.Load()
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}
	if dials.Load() != prior {
		t.Fatal("private rebind dialed")
	}
	if e = api.DeleteWebhook(ctx, f.project, hook.ID, "delete_hook"); e != nil {
		t.Fatal(e)
	}
	f.pool.QueryRow(ctx, `SELECT count(*) FROM nb_webhook_tasks WHERE state='pending'`).Scan(&pending)
	if pending != 0 {
		t.Fatal("revocation left new attempts")
	}
	events, e := api.Events(ctx, f.project, backend.ListOptions{MessageID: result.Results[0].MessageID})
	if e != nil || len(events.Items) != 2 {
		t.Fatal(events, e)
	}
	raw, _ := json.Marshal(events)
	if bytes.Contains(raw, []byte("device_id")) || bytes.Contains(raw, []byte("secret_cipher")) {
		t.Fatal("event privacy")
	}
}
