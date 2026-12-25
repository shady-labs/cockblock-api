package postgres

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/outbox"
)

func TestOutboxClaimsAcrossConnections(t *testing.T) {
	connection := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("set OVERLINE_GO_TEST_DATABASE_URL to a disposable local migrated database")
	}
	location, err := url.Parse(connection)
	if err != nil || (location.Hostname() != "127.0.0.1" && location.Hostname() != "localhost" && location.Hostname() != "::1") || !strings.HasPrefix(location.Path, "/cockblock_go_test") {
		t.Fatal("expected a disposable loopback database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := Open(ctx, connection, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	workspace := "go-outbox-" + strings.ToLower(rand.Text()[:12])
	now := time.Now().Truncate(time.Millisecond)
	for _, statement := range []string{
		"INSERT INTO overline.workspaces (slug, token_hash, name, created) VALUES ($1,$1,'Go outbox test',$2)",
		"INSERT INTO overline.subscriptions (workspace,id,name,url,event,created) VALUES ($1,'sub','Fixture','https://example.invalid/webhook','both',$2)",
		"INSERT INTO overline.outbox (workspace,id,subscription,event,payload,due,created) VALUES ($1,'one','sub','down','{}',$2,$2),($1,'two','sub','recovery','{}',$2,$2)",
	} {
		if _, err := store.pool.Exec(ctx, statement, workspace, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(statement, "INTO overline.workspaces") {
			defer func() {
				cleanup, end := context.WithTimeout(context.Background(), 3*time.Second)
				defer end()
				for _, query := range []string{
					"DELETE FROM overline.subscriptions WHERE workspace=$1",
					"DELETE FROM overline.workspaces WHERE slug=$1",
				} {
					if _, err := store.pool.Exec(cleanup, query, workspace); err != nil {
						t.Error(err)
					}
				}
			}()
		}
	}

	type claimed struct {
		items []outbox.Delivery
		err   error
	}
	batches := make(chan claimed, 2)
	for range 2 {
		go func() {
			items, err := store.ClaimDeliveries(ctx, workspace, now, 2)
			batches <- claimed{items, err}
		}()
	}
	seen := make(map[string]outbox.Delivery)
	for range 2 {
		batch := <-batches
		if batch.err != nil {
			t.Fatal(batch.err)
		}
		for _, delivery := range batch.items {
			if _, exists := seen[delivery.ID]; exists {
				t.Fatal("delivery claimed twice with an active lease")
			}
			seen[delivery.ID] = delivery
		}
	}
	if len(seen) != 2 {
		t.Fatalf("claimed %d deliveries, want 2", len(seen))
	}

	expired := now.Add(deliveryLease)
	reclaimed, err := store.ClaimDeliveries(ctx, workspace, expired, 2)
	if err != nil || len(reclaimed) != 2 {
		t.Fatalf("need both expired deliveries, got %d: %v", len(reclaimed), err)
	}
	for _, delivery := range reclaimed {
		result := outbox.Completion{Attempts: 1, State: "delivered", Due: expired, Detail: "verified"}
		if won, err := store.FinishDelivery(ctx, workspace, seen[delivery.ID], result); err != nil || won {
			t.Fatalf("expired claim completed: %t %v", won, err)
		}
		if won, err := store.FinishDelivery(ctx, workspace, delivery, result); err != nil || !won {
			t.Fatalf("current claim did not complete: %t %v", won, err)
		}
	}
	items, err := store.ClaimDeliveries(ctx, workspace, expired.Add(time.Minute), 2)
	if err != nil || len(items) != 0 {
		t.Fatalf("terminal deliveries should not be reclaimed: %d %v", len(items), err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO overline.outbox
		(workspace,id,subscription,event,payload,due,created) VALUES ($1,'retry','sub','down','{}',$2,$2)`,
		workspace, expired.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	clock := expired
	var sent []string
	dispatcher := outbox.Dispatcher{
		Queue: store,
		Now:   func() time.Time { return clock },
		Send: func(_ context.Context, delivery outbox.Delivery) outbox.Result {
			sent = append(sent, delivery.ID)
			return outbox.Result{OK: len(sent) == 2, Detail: "test transport"}
		},
	}
	if err := dispatcher.Run(ctx, workspace); err != nil {
		t.Fatal(err)
	}
	clock = expired.Add(29 * time.Second)
	if err := dispatcher.Run(ctx, workspace); err != nil || len(sent) != 1 {
		t.Fatalf("retry ran before backoff: %v %v", sent, err)
	}
	clock = expired.Add(30 * time.Second)
	if err := dispatcher.Run(ctx, workspace); err != nil || len(sent) != 2 || sent[0] != sent[1] {
		t.Fatalf("retry must reuse the same delivery ID: %v %v", sent, err)
	}
	var state string
	var attempts int
	if err := store.pool.QueryRow(ctx, "SELECT state,attempts FROM overline.outbox WHERE workspace=$1 AND id='retry'", workspace).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "delivered" || attempts != 2 {
		t.Fatalf("retry completion = %s (%d attempts)", state, attempts)
	}
	for _, statement := range []string{
		`INSERT INTO overline.outbox(workspace,id,subscription,event,payload,due,created) VALUES($1,'cancel','sub','down','{}',0,0),($1,'manual','sub','test','{}',0,0)`,
		`UPDATE overline.subscriptions SET enabled=false WHERE workspace=$1`,
		`UPDATE overline.subscriptions SET enabled=true WHERE workspace=$1`,
	} {
		if _, err := store.pool.Exec(ctx, statement, workspace); err != nil {
			t.Fatal(err)
		}
	}
	items, err = store.ClaimDeliveries(ctx, workspace, clock, 2)
	if err != nil || len(items) != 1 || items[0].ID != "manual" {
		t.Fatal("disabled deliveries were not cancelled", err)
	}
	if err := store.pool.QueryRow(ctx, "SELECT state FROM overline.outbox WHERE workspace=$1 AND id='cancel'", workspace).Scan(&state); err != nil || state != "cancelled" {
		t.Fatal("missing cancellation receipt", err)
	}

}
