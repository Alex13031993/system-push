// SPDX-License-Identifier: AGPL-3.0-only

package productenrollment

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http/httptest"
	"os"
	"path/filepath"
	"pushservice/internal/core"
	"pushservice/internal/postgres"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestPostgresProductEnrollment(t *testing.T) {
	dsn := os.Getenv("PRODUCT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated PostgreSQL17 DSN required")
	}
	ctx := context.Background()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	migrations, _ := filepath.Glob("../../migrations/*.sql")
	sort.Strings(migrations)
	for _, name := range migrations {
		b, _ := os.ReadFile(name)
		if _, e = pool.Exec(ctx, string(b)); e != nil {
			t.Fatal(name, e)
		}
	}
	s := &Store{Pool: pool}
	d, device, issuer, grant := fixture(t)
	pub, _ := x509.MarshalPKIXPublicKey(&issuer.PublicKey)
	if e = s.CreateProject(ctx, d.ProjectID, base64.StdEncoding.EncodeToString(pub)); e != nil {
		t.Fatal(e)
	}
	if e = s.CreateApplication(ctx, d.ProjectID, d.ApplicationID, d.Package, d.Certificate, d.Provider); e != nil {
		t.Fatal(e)
	}
	enroll := func(desc Descriptor, g SignedGrant) (Receipt, error) {
		raw, _ := json.Marshal(desc)
		r := EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(raw), Grant: g}
		c, e := s.Challenge(ctx, r)
		if e != nil {
			return Receipt{}, e
		}
		nonce, _ := base64.StdEncoding.DecodeString(c.Nonce)
		hash := sha256.Sum256(nonce)
		sig, _ := ecdsa.SignASN1(rand.Reader, device, hash[:])
		r.Proof = "invalid-proof"
		if _, bad := s.Complete(ctx, r); !errors.Is(bad, ErrDenied) {
			t.Fatalf("invalid proof accepted %v", bad)
		}
		r.Proof = base64.StdEncoding.EncodeToString(sig)
		one, e := s.Complete(ctx, r)
		if e != nil {
			return one, e
		}
		two, e := s.Complete(ctx, r)
		if e != nil || one != two {
			t.Fatalf("idempotent receipt mismatch %v", e)
		}
		return one, nil
	}
	receipt, e := enroll(d, grant)
	if e != nil {
		t.Fatal(e)
	}
	if receipt.DeviceID == "" || receipt.InstallationID == "" || receipt.Generation == "" {
		t.Fatal(receipt)
	}
	var counter int64
	pool.QueryRow(ctx, `SELECT next_sequence FROM devices WHERE id=$1`, receipt.DeviceID).Scan(&counter)
	if counter != 1 {
		t.Fatal("registration allocated sequence", counter)
	}
	// Existing allocator continues unchanged; re-enrollment must not reset it.
	pool.Exec(ctx, `UPDATE devices SET next_sequence=77 WHERE id=$1`, receipt.DeviceID)
	d.DeviceID = receipt.DeviceID
	d.Generation = receipt.Generation
	d.RequestID = "req_reconcile"
	raw, _ := json.Marshal(d)
	g := Grant{1, d.ProjectID, d.ApplicationID, d.Provider, d.RequestID, Hash(raw), "grant_reconcile", time.Now().Unix() - 1, time.Now().Unix() + 60}
	signed, _ := SignGrant(g, issuer)
	same, e := enroll(d, signed)
	if e != nil {
		t.Fatal(e)
	}
	if same.InstallationID != receipt.InstallationID {
		t.Fatal("address changed during reconcile")
	}
	pool.QueryRow(ctx, `SELECT next_sequence FROM devices WHERE id=$1`, receipt.DeviceID).Scan(&counter)
	if counter != 77 {
		t.Fatal("counter reset", counter)
	}

	// A lost binding must not produce a success receipt or silently change sequence scope.
	if _, e = pool.Exec(ctx, `UPDATE installations SET device_id=NULL WHERE id=$1`, receipt.InstallationID); e != nil {
		t.Fatal(e)
	}
	d.RequestID = "req_lost_binding"
	raw, _ = json.Marshal(d)
	g.RequestID = d.RequestID
	g.Digest = Hash(raw)
	g.ID = "grant_lost_binding"
	signed, _ = SignGrant(g, issuer)
	if _, e = enroll(d, signed); !errors.Is(e, ErrRecoveryRequired) {
		t.Fatalf("lost binding falsely reported healthy: %v", e)
	}
	// Fixture repair only in the disposable test DB, not a product recovery mechanism.
	if _, e = pool.Exec(ctx, `UPDATE installations SET device_id=$1 WHERE id=$2`, receipt.DeviceID, receipt.InstallationID); e != nil {
		t.Fatal(e)
	}
	// A different server incarnation cannot recreate an old stream using a retained ID.
	d.RequestID = "req_lost"
	d.Generation = "different-incarnation"
	raw, _ = json.Marshal(d)
	g.RequestID = d.RequestID
	g.Digest = Hash(raw)
	g.ID = "grant_lost"
	signed, _ = SignGrant(g, issuer)
	if _, e = enroll(d, signed); !errors.Is(e, ErrRecoveryRequired) {
		t.Fatalf("lost allocator not rejected %v", e)
	}
	// A retained assigned ID absent from server cannot silently become a fresh device.
	d.RequestID = "req_unknown"
	d.Generation = receipt.Generation
	d.DeviceID = "dev_unknown"
	raw, _ = json.Marshal(d)
	g.RequestID = d.RequestID
	g.Digest = Hash(raw)
	g.ID = "grant_unknown"
	signed, _ = SignGrant(g, issuer)
	if _, e = enroll(d, signed); !errors.Is(e, ErrRecoveryRequired) {
		t.Fatalf("unknown identity accepted %v", e)
	}
	// A new OS installation instance gets a new application address, same device stream.
	d.RequestID = "req_reinstall"
	d.DeviceID = receipt.DeviceID
	d.Instance = "new_instance"
	raw, _ = json.Marshal(d)
	g.RequestID = d.RequestID
	g.Digest = Hash(raw)
	g.ID = "grant_reinstall"
	signed, _ = SignGrant(g, issuer)
	newReceipt, e := enroll(d, signed)
	if e != nil {
		t.Fatal(e)
	}
	if newReceipt.InstallationID == receipt.InstallationID || newReceipt.DeviceID != receipt.DeviceID {
		t.Fatal("bad reinstall lifecycle")
	}
	var old string
	pool.QueryRow(ctx, `SELECT status FROM installations WHERE id=$1`, receipt.InstallationID).Scan(&old)
	if old != "revoked" {
		t.Fatal("old instance retained authority")
	}

	repo, e := postgres.Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	handler := &Handler{Store: s, Messages: core.NewService(repo), AdminToken: strings.Repeat("a", 40)}
	token := strings.Repeat("b", 40)
	_, e = pool.Exec(ctx, `INSERT INTO product_service_credentials(token_sha256,project_id,capability) VALUES($1,$2,'message.send')`, Hash([]byte(token)), d.ProjectID)
	if e != nil {
		t.Fatal(e)
	}
	send := func(project, credential string) int {
		body, _ := json.Marshal(map[string]any{"project_id": project, "target": map[string]string{"installation_id": newReceipt.InstallationID}, "ttl_seconds": 300, "priority": "normal", "data": map[string]string{"synthetic": "product-enrollment"}})
		request := httptest.NewRequest("POST", "/v3/messages", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+credential)
		request.Header.Set("Idempotency-Key", "product-integration-message")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	if got := send(d.ProjectID, ""); got != 401 {
		t.Fatalf("anonymous send %d", got)
	}
	if got := send("other_project", token); got != 403 {
		t.Fatalf("cross-project send %d", got)
	}
	for range 2 {
		if got := send(d.ProjectID, token); got != 202 {
			t.Fatalf("authorized send %d", got)
		}
	}
	var messages, outbox int
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE installation_id=$1`, newReceipt.InstallationID).Scan(&messages); e != nil {
		t.Fatal(e)
	}
	if e = pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id IN(SELECT id FROM messages WHERE installation_id=$1)`, newReceipt.InstallationID).Scan(&outbox); e != nil {
		t.Fatal(e)
	}
	if messages != 1 || outbox != 1 {
		t.Fatalf("durable idempotent handoff messages=%d outbox=%d", messages, outbox)
	}
	if e = s.ChangeAuthority(ctx, d.ProjectID, "installation", newReceipt.InstallationID, ""); e != nil {
		t.Fatal(e)
	}
	d.RequestID = "req_revoked"
	raw, _ = json.Marshal(d)
	g.RequestID = d.RequestID
	g.Digest = Hash(raw)
	g.ID = "grant_revoked"
	signed, _ = SignGrant(g, issuer)
	if _, e = enroll(d, signed); !errors.Is(e, ErrDenied) {
		t.Fatalf("revoked installation reactivated: %v", e)
	}

}
