package worker

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/network"
	"github.com/shady-labs/cockblock-api/internal/outbox"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

type fixture struct {
	*Worker
	t         *testing.T
	workspace string
	ctx       context.Context
	now       time.Time
}

func setup(t *testing.T) *fixture {
	dsn := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires a disposable PostgreSQL database")
	}
	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Path, "/cockblock_go_test") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		t.Fatal("expected a disposable local database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	store, err := postgres.Open(ctx, dsn, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	f := &fixture{New(store.Pool()), t, "go-worker-" + strings.ToLower(rand.Text()[:12]), ctx, time.Now().Truncate(time.Millisecond)}
	f.exec("INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES($1,$1,'Fixture',0)")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, q := range []string{"DELETE FROM overline.subscriptions WHERE workspace=$1", "DELETE FROM overline.incidents WHERE workspace=$1", "DELETE FROM overline.monitors WHERE workspace=$1", "DELETE FROM overline.workspaces WHERE slug=$1"} {
			if _, err := f.pool.Exec(ctx, q, f.workspace); err != nil {
				t.Error(err)
			}
		}
	})
	return f
}

func (f *fixture) exec(query string, params ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, query, append([]any{f.workspace}, params...)...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) count(table string, want int) {
	f.t.Helper()
	var n int
	err := f.pool.QueryRow(f.ctx, "SELECT count(*) FROM overline."+table+" WHERE workspace=$1", f.workspace).Scan(&n)
	if err != nil || n != want {
		f.t.Fatalf("count %s: %d want %d, err %v", table, n, want, err)
	}
}

func (f *fixture) claim() monitor {
	f.t.Helper()
	rows, err := f.claimMonitors(f.ctx, f.workspace, f.now, 1)
	if err != nil || len(rows) != 1 {
		f.t.Fatalf("claim: rows=%d err=%v", len(rows), err)
	}
	return rows[0]
}

func (f *fixture) seed() {
	f.exec(`INSERT INTO overline.monitors(workspace,id,name,kind,target,period,timeout,slow,threshold,published,state,created,due)
 VALUES($1,'api','API','http','https://example.invalid',30,8,500,2,true,'operational',0,0)`)
	f.exec(`INSERT INTO overline.subscriptions(workspace,id,name,url,event,created)
 VALUES($1,'hook','Test','https://example.invalid','both',0)`)
}

func TestClaimsTransitionsAndReplays(t *testing.T) {
	f := setup(t)
	f.seed()
	const down = "down"
	var wg sync.WaitGroup
	claims := make(chan monitor, 2)
	for range 2 {
		wg.Go(func() {
			rows, err := f.claimMonitors(f.ctx, f.workspace, f.now, 12)
			if err != nil {
				t.Error(err)
			}
			for _, r := range rows {
				claims <- r
			}
		})
	}
	wg.Wait()
	if len(claims) != 1 {
		t.Fatalf("concurrent claims %d", len(claims))
	}
	stale := <-claims
	f.now = f.now.Add(91 * time.Second)
	current := f.claim()
	if stale.Lease == current.Lease {
		t.Fatal("claim lease not rotated")
	}
	finish := func(m monitor, state string) {
		t.Helper()
		if err := f.recordCheck(f.ctx, m, network.Result{Region: "iad1", State: state, Detail: "result"}, f.now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	finish(stale, down)
	f.count("checks", 0)
	finish(current, down)
	finish(current, down)
	f.count("checks", 1)
	f.count("incidents", 0)
	f.count("outbox", 0)
	for _, state := range []string{down, down, "degraded"} {
		f.now = f.now.Add(30 * time.Second)
		finish(f.claim(), state)
	}
	f.count("checks", 4)
	f.count("incidents", 1)
	f.count("incident_updates", 2)
	f.count("outbox", 2)
	var id, state string
	var resolved int64
	var published bool
	if err := f.pool.QueryRow(f.ctx, "SELECT id,state,resolved,published FROM overline.incidents WHERE workspace=$1 AND automatic", f.workspace).Scan(&id, &state, &resolved, &published); err != nil || state != "resolved" || !published || resolved != f.now.UnixMilli() {
		t.Fatalf("incident mismatch %s %v", state, err)
	}
	for i := range 2 {
		deliveries, err := f.queue.ClaimDeliveries(f.ctx, f.workspace, f.now, 6)
		if err != nil || len(deliveries) != 1 {
			t.Fatalf("expected ordered deliveries: %d %v", len(deliveries), err)
		}
		d := deliveries[0]
		if i == 0 {
			if ok, e := f.queue.FinishDelivery(f.ctx, f.workspace, d, outbox.Completion{Attempts: 1, State: "queued", Due: f.now.Add(time.Second)}); !ok || e != nil {
				t.Fatal(e)
			}
			early, e := f.queue.ClaimDeliveries(f.ctx, f.workspace, f.now, 6)
			if e != nil || len(early) != 0 {
				t.Fatal("recovery overtook retry")
			}
			f.now = f.now.Add(time.Second)
			retry, e := f.queue.ClaimDeliveries(f.ctx, f.workspace, f.now, 6)
			if e != nil || len(retry) != 1 || retry[0].ID != d.ID {
				t.Fatal("expected same delivery")
			}
			d = retry[0]
		}
		if ok, e := f.queue.FinishDelivery(f.ctx, f.workspace, d, outbox.Completion{Attempts: d.Attempts + 1, State: "delivered", Due: f.now}); !ok || e != nil {
			t.Fatal(e)
		}
		var payload struct {
			DeliveryID, Event, Workspace, Incident, State, Detail, Time string
			Monitor                                                     struct{ ID, Name, Type string }
		}
		if err := json.Unmarshal([]byte(d.Payload), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.DeliveryID != d.ID || payload.Workspace != f.workspace || payload.Incident != id || payload.Detail != "result" || payload.Monitor.ID != "api" || payload.Monitor.Type != "http" || payload.Monitor.Name != "API" || payload.State != []string{"down", "degraded"}[i] || payload.Event != []string{"down", "recovery"}[i] {
			t.Fatal("incorrect webhook event")
		}
	}
	f.now = f.now.Add(30 * time.Second)
	edited := f.claim()
	f.exec("UPDATE overline.monitors SET paused=true WHERE workspace=$1")
	finish(edited, down)
	f.count("checks", 4)
}

func TestRollbackAndLocalExclusion(t *testing.T) {
	f := setup(t)
	f.seed()
	// Force the state update to fail after the check is inserted. Both writes
	// must roll back and the original claim must remain fenced.
	f.exec("UPDATE overline.monitors SET failures=2147483647 WHERE workspace=$1")
	if got, err := f.claimMonitors(f.ctx, f.workspace, f.now, 1, "api"); err != nil || len(got) != 0 {
		t.Fatal("excluded monitor was claimed", err)
	}
	claimed := f.claim()
	err := f.recordCheck(f.ctx, claimed, network.Result{Region: "iad1", State: "down", Detail: "HTTP 503"}, f.now.UnixMilli())
	if err == nil {
		t.Fatal("expected failure counter overflow")
	}
	f.count("checks", 0)
	f.count("incidents", 0)
	f.count("outbox", 0)
	if err := f.recordCheck(f.ctx, claimed, network.Result{Region: "iad1", State: "operational", Detail: "HTTP 200"}, f.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.count("checks", 1)
}

func TestInfrastructureDedupAndRecovery(t *testing.T) {
	f := setup(t)
	f.exec(`INSERT INTO overline.subscriptions(workspace,id,name,url,event,created)
 VALUES($1,'resource','Test','https://example.invalid','infrastructure',0)`)
	f.exec(`INSERT INTO overline.servers(workspace,id,name,token_hash,created)
 VALUES($1,'agent','host',$1,0)`)
	run := func(now int64, want int) {
		t.Helper()
		if err := f.infrastructure(f.ctx, f.workspace, now); err != nil {
			t.Fatal(err)
		}
		f.count("outbox", want)
	}
	run(0, 0)
	f.exec(`UPDATE overline.servers SET history='[{"time":1000,"cpu":93}]' WHERE workspace=$1`)
	run(1000, 1)
	run(2000, 1)
	run(91000, 1)
	run(91001, 2)
	run(92000, 2)
	f.exec(`UPDATE overline.servers SET history='[{"time":93000,"cpu":89}]' WHERE workspace=$1`)
	run(93000, 3)
	run(94000, 3)
	var detail string
	if err := f.pool.QueryRow(f.ctx, `SELECT payload FROM overline.outbox WHERE workspace=$1 AND event='infrastructure_recovery'`, f.workspace).Scan(&detail); err != nil || !strings.Contains(detail, `"previous":["Offline"]`) || !strings.Contains(detail, `"problems":[]`) {
		t.Fatal("expected recovery event", err)
	}
	f.exec(`UPDATE overline.servers SET history='[{"time":95000,"services":{"docker":"ok","config":"ok","containers":[{"name":"db","state":"dead"}],"checks":[{"name":"dns","up":false}]}}]' WHERE workspace=$1`)
	run(95000, 4)
	f.exec(`UPDATE overline.servers SET history='[{"time":96000,"services":{"docker":"limited","config":"ok","containers":[],"checks":[]}}]' WHERE workspace=$1`)
	run(96000, 5)
	run(96500, 5)
	if err := f.pool.QueryRow(f.ctx, `SELECT payload FROM overline.outbox WHERE workspace=$1 AND created=96000`, f.workspace).Scan(&detail); err != nil || !strings.Contains(detail, "Container · db") || !strings.Contains(detail, "Check failed · dns") || !strings.Contains(detail, "Docker coverage limited") {
		t.Fatal("missing partial report evidence", err)
	}
	f.exec(`UPDATE overline.servers SET history='[{"time":97000,"services":{"docker":"ok","config":"ok","containers":[{"name":"db","state":"running","health":"healthy"}],"checks":[{"name":"dns","up":true}]}}]' WHERE workspace=$1`)
	run(97000, 6)
	run(98000, 6)
	if err := f.pool.QueryRow(f.ctx, `SELECT event FROM overline.outbox WHERE workspace=$1 AND created=97000`, f.workspace).Scan(&detail); err != nil || detail != "infrastructure_recovery" {
		t.Fatal("reliable recovery missing", err)
	}
}

// Full-cycle tests must run in a separate worker-only database. They visit all
// tenants and would otherwise race independent packages' outbox fixtures.
func TestScheduledCycle(t *testing.T) {
	if os.Getenv("OVERLINE_GO_TEST_WORKER_ONLY") != "1" {
		t.Skip("requires a dedicated disposable worker database")
	}
	f := setup(t)
	f.seed()
	f.Worker.now = func() time.Time { return f.now }
	f.Worker.probe = func(context.Context, monitor, time.Time) network.Result {
		return network.Result{Region: "iad1", State: "down", Detail: "HTTP 503"}
	}
	sent := make(chan outbox.Delivery, 2)
	f.send = func(_ context.Context, d outbox.Delivery) outbox.Result {
		sent <- d
		return outbox.Result{OK: true, Detail: "HTTP 204"}
	}
	for range 3 {
		if err := f.Tick(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(31 * time.Second)
	}
	f.count("checks", 3)
	f.count("incidents", 1)
	if len(sent) != 1 || (<-sent).Event != "down" {
		t.Fatal("expected one dispatched outage")
	}
	var state string
	if err := f.pool.QueryRow(f.ctx, "SELECT state FROM overline.outbox WHERE workspace=$1", f.workspace).Scan(&state); err != nil || state != "delivered" {
		t.Fatal(state, err)
	}
	var seen int64
	if err := f.pool.QueryRow(f.ctx, "SELECT value FROM overline.runtime WHERE key='worker'").Scan(&seen); err != nil || seen < f.now.Add(-31*time.Second).UnixMilli() {
		t.Fatal("worker heartbeat not advanced", err)
	}
	var completed int64
	if err := f.pool.QueryRow(f.ctx, "SELECT value FROM overline.runtime WHERE key='worker_completed'").Scan(&completed); err != nil || completed < seen {
		t.Fatal("missing completed cycle", err)
	}
	block := make(chan struct{})
	started := make(chan struct{})
	f.probe = func(context.Context, monitor, time.Time) network.Result {
		close(started)
		<-block
		return network.Result{Region: "iad1", State: "operational"}
	}
	result := make(chan error, 1)
	go func() { result <- f.Tick(f.ctx) }()
	select {
	case <-started:
	case <-f.ctx.Done():
		t.Fatal("probe not started")
	}
	// The worker starts probes before it commits the heartbeat. Wait for the scheduler gate.
	select {
	case f.gate <- struct{}{}:
		<-f.gate
	case <-f.ctx.Done():
		close(block)
		t.Fatal("scheduler did not finish")
	}
	var heartbeat, still int64
	if err := f.pool.QueryRow(f.ctx, "SELECT (SELECT value FROM overline.runtime WHERE key='worker'),(SELECT value FROM overline.runtime WHERE key='worker_completed')").Scan(&heartbeat, &still); err != nil || still != completed || heartbeat <= seen {
		close(block)
		t.Fatal("heartbeat incorrectly counted as completion", err)
	}
	close(block)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestRemoteCoverage(t *testing.T) {
	if os.Getenv("OVERLINE_GO_TEST_WORKER_ONLY") != "1" {
		t.Skip("requires isolated worker cycle")
	}
	f := setup(t)
	f.seed()
	f.exec("UPDATE overline.monitors SET region='bom1',period=300,failures=1 WHERE workspace=$1")
	m := f.claim()
	t.Cleanup(func() {
		_, err := f.pool.Exec(context.Background(), "DELETE FROM overline.runtime WHERE key='probe_bom1'")
		if err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < 2; i++ {
		if ok, err := f.reserve(f.ctx, m); err != nil || ok != (i == 0) {
			t.Fatal("dispatch budget", ok, err)
		}
	}
	for _, r := range []network.Result{{}, {Region: "sin1", State: "down"}, {Region: "iad1", State: "operational"}} {
		if err := f.recordCheck(f.ctx, m, r, f.now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		f.count("checks", 0)
		f.count("incidents", 0)
		f.count("outbox", 0)
		var gap bool
		if err := f.pool.QueryRow(f.ctx, "SELECT coverage_gap IS NOT NULL AND failures=1 AND checked IS NULL AND state='operational' FROM overline.monitors WHERE workspace=$1", f.workspace).Scan(&gap); err != nil || !gap {
			t.Fatal("gap altered target", err)
		}
		f.now = f.now.Add(301 * time.Second)
		m = f.claim()
	}
	down := network.Result{Region: "bom1", State: "down", Code: 503, Duration: new(18), Detail: "HTTP 503"}
	f.exec("UPDATE overline.monitors SET region='iad1' WHERE workspace=$1")
	if err := f.recordCheck(f.ctx, m, down, f.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.count("checks", 0)
	f.exec("UPDATE overline.monitors SET region='bom1' WHERE workspace=$1")
	m = f.claim()
	if err := f.recordCheck(f.ctx, m, down, f.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.count("checks", 1)
	f.count("incidents", 1)
	f.count("outbox", 1)
}
