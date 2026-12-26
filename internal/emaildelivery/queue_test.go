package emaildelivery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func TestClaimAndFinish(t *testing.T) {
	dsn := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("disposable local PostgreSQL required")
	}
	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Path, "/cockblock_go_test") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("local fixture required")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	store, err := postgres.Open(ctx, dsn, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db := store.Pool()
	w := "go-mail-" + strings.ToLower(rand.Text()[:10])
	now := time.Date(2032, 3, 6, 12, 0, 0, 0, time.UTC)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := db.Exec(ctx, query, append([]any{w}, args...)...); e != nil {
			t.Fatal(e)
		}
	}
	exec(`INSERT INTO overline.workspaces(slug,name,token_hash,created) VALUES($1,'Fixture',$1,0)`)
	defer exec("DELETE FROM overline.workspaces WHERE slug=$1")
	defer exec("DELETE FROM overline.email_quota WHERE day=$2||':'||$1", now.Format(time.DateOnly))
	exec(`INSERT INTO overline.email_recipients(workspace,id,email,created) VALUES($1,'rc','nobody@example.invalid',0)`)
	s := fixture(t)
	enqueue := func(id string) {
		exec(`INSERT INTO overline.email_outbox(workspace,id,recipient,event,due,created) VALUES ($1,$2,'rc','verify',$3,$3)`, id, now.UnixMilli())
	}
	claim := func(want int) Job {
		t.Helper()
		jobs, e := s.Claim(ctx, db, w, now, 3)
		if e != nil || len(jobs) != want {
			t.Fatalf("claim %d want %d err %v", len(jobs), want, e)
		}
		if want > 0 {
			return jobs[0]
		}
		return Job{}
	}
	send := func(j Job) {
		t.Helper()
		if e := j.Run(ctx, func() time.Time { return now }); e != nil {
			t.Fatal(e)
		}
	}
	state := func(id, want string) {
		t.Helper()
		var got string
		if e := db.QueryRow(ctx, "SELECT state FROM overline.email_outbox WHERE workspace=$1 AND id=$2", w, id).Scan(&got); e != nil || got != want {
			t.Fatalf("state %s want %s %v", got, want, e)
		}
	}
	calls := 0
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		status := http.StatusCreated
		if calls == 1 {
			status = 429
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"messageId":"accepted"}`))}, nil
	})
	enqueue("first")
	first := claim(1)
	claim(0)
	send(first)
	state("first", "queued")
	claim(0)
	now = now.Add(30 * time.Second)
	retry := claim(1)
	send(first)
	if calls != 1 {
		t.Fatal("orphaned lease sent twice")
	}
	send(retry)
	state("first", "accepted")
	var hash string
	expected := sha256.Sum256([]byte(s.verificationToken(w, "first")))
	if e := db.QueryRow(ctx, "SELECT token_hash FROM overline.email_recipients WHERE workspace=$1", w).Scan(&hash); e != nil || hash != hex.EncodeToString(expected[:]) {
		t.Fatal("proof mismatch")
	}
	enqueue("removed")
	removed := claim(1)
	exec("UPDATE overline.email_outbox SET state='cancelled' WHERE workspace=$1 AND id='removed'")
	send(removed)
	if calls != 2 {
		t.Fatal("cancelled request sent")
	}
	exec("UPDATE overline.email_recipients SET verified=true, token_hash=NULL,expires=NULL WHERE workspace=$1")
	exec("INSERT INTO overline.email_rules(workspace,id,name,source,settings,created) VALUES($1,'rule','rule','servers','{}',0)")
	exec("INSERT INTO overline.email_targets(workspace,rule,recipient) VALUES($1,'rule','rc')")
	exec("INSERT INTO overline.servers(workspace,id,name,token_hash,created) VALUES($1,'vm','host',$1,0)")
	exec(`INSERT INTO overline.email_outbox(workspace,id,recipient,rule,event,payload,due,created)
 VALUES ($1,'down','rc','rule','infrastructure','{"resource":"vm"}',$2,$2),
 ($1,'up','rc','rule','infrastructure_recovery','{"resource":"vm"}',$2,$3)`, now.UnixMilli(), now.UnixMilli()+1)
	down := claim(1)
	if down.delivery.id != "down" {
		t.Fatal("reordered transition")
	}
	send(down)
	state("down", "accepted")
	exec("DELETE FROM overline.servers WHERE workspace=$1")
	claim(0)
	state("up", "cancelled")
	exec("UPDATE overline.email_quota SET used=$2 WHERE day=$3||':'||$1", WorkspaceLimit, now.Format(time.DateOnly))
	exec("INSERT INTO overline.email_outbox(workspace,id,recipient,rule,event,due,created) VALUES($1,'test','rc','rule','test',$2,$2)", now.UnixMilli())
	claim(0)
	state("test", "failed")
}
