// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"encoding/json"
	"net/url"
	"pushservice/internal/postgres"
	"pushservice/sdk/backend"
	"testing"
	"time"
)

func TestPreparationDoesNotFabricateSuccessfulWriteTimestamp(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var sent SendResult
	json.Unmarshal(f.call("POST", f.path("messages"), f.token, "preparation_only", f.message(), 202), &sent)
	id := sent.Results[0].MessageID
	cfg := f.pool.Config()
	uri, _ := url.Parse(cfg.ConnString())
	q := uri.Query()
	q.Set("search_path", cfg.ConnConfig.RuntimeParams["search_path"])
	q.Set("pool_max_conns", "4")
	uri.RawQuery = q.Encode()
	repo, e := postgres.Open(ctx, uri.String())
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	var device string
	if e = f.pool.QueryRow(ctx, `SELECT device_id FROM installations WHERE id=$1`, f.installation).Scan(&device); e != nil {
		t.Fatal(e)
	}
	prepared, e := repo.PrepareForDevice(ctx, id, device)
	if e != nil || prepared.Message.Sequence == 0 {
		t.Fatal(e)
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	api, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	events, e := api.Events(ctx, f.project, backend.ListOptions{MessageID: id})
	if e != nil {
		t.Fatal(e)
	}
	seen := false
	for _, event := range events.Items {
		if event.Type == "delivery.prepared" {
			seen = true
			if event.FirstWriteAt != nil || event.LastWriteAt != nil || event.AttemptCount != 0 {
				t.Fatal("preparation fabricated successful write", event.Type, event.FirstWriteAt, event.LastWriteAt, event.AttemptCount)
			}
		}
	}
	if !seen {
		t.Fatal("preparation observation missing")
	}
	// Real M2 accounting method is tested separately from the physical writer here.
	if e = repo.MarkDeviceAttempt(ctx, id, device, prepared.Message.Sequence); e != nil {
		t.Fatal(e)
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	events, e = api.Events(ctx, f.project, backend.ListOptions{MessageID: id})
	if e != nil {
		t.Fatal(e)
	}
	var first time.Time
	for _, event := range events.Items {
		if event.Type == "transport.write_observed" {
			if event.FirstWriteAt == nil || event.LastWriteAt == nil || !event.FirstWriteAt.Equal(*event.LastWriteAt) {
				t.Fatal("actual first write not sourced from successful accounting")
			}
			first = *event.FirstWriteAt
		}
	}
	if first.IsZero() {
		t.Fatal("write observation missing")
	}
	if e = repo.MarkDeviceAttempt(ctx, id, device, prepared.Message.Sequence); e != nil {
		t.Fatal(e)
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	events, e = api.Events(ctx, f.project, backend.ListOptions{MessageID: id})
	if e != nil {
		t.Fatal(e)
	}
	for _, event := range events.Items {
		if event.Type == "delivery.retry_observed" && event.FirstWriteAt != nil {
			t.Fatal("unqualified first-write timestamp after multiple writes")
		}
	}
}
