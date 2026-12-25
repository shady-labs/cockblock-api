package postgres

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
)

func TestRadarVisibility(t *testing.T) {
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
	// Never reuse a workspace, even on a disposable database.
	item := catalog[0]
	_, err = store.pool.Exec(ctx, "INSERT INTO overline.workspaces(slug,token_hash,name,created,page_enabled) VALUES ('pilot','fixture-radar','Fixture',0,true)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, query := range []string{"DELETE FROM overline.monitors WHERE workspace='pilot'", "DELETE FROM overline.workspaces WHERE slug='pilot'"} {
			if _, e := store.pool.Exec(context.Background(), query); e != nil {
				t.Error(e)
			}
		}
	}()
	_, err = store.pool.Exec(ctx, `INSERT INTO overline.monitors(workspace,id,name,kind,target,period,timeout,slow,threshold,published,created,due)
 VALUES('pilot',$1,$2,'http',$3,120,8,500,2,false,0,123456)`, item.id, item.label, item.url)
	if err != nil {
		t.Fatal(err)
	}
	checkRadarHistory(t, ctx, store, item.id)
	checkMetricStorage(t, ctx, store)
	for _, tc := range []struct {
		change, want string
		public       int
	}{
		{"", "radar", 1},
		{"UPDATE overline.monitors SET published=true WHERE workspace='pilot'", "both", 1},
		{"UPDATE overline.monitors SET paused=true WHERE workspace='pilot'", "status", 0},
		{"UPDATE overline.monitors SET paused=false, target='https://example.invalid/' WHERE workspace='pilot'", "status", 0},
		{"UPDATE overline.workspaces SET page_enabled=false WHERE slug='pilot'", "private", 0},
	} {
		if tc.change != "" {
			if _, err := store.pool.Exec(ctx, tc.change); err != nil {
				t.Fatal(err)
			}
		}
		if tc.want == "both" {
			stamp := time.Now().UnixMilli()
			if _, e := store.pool.Exec(ctx, "UPDATE overline.monitors SET checked=$1,state='operational' WHERE workspace='pilot'", stamp); e != nil {
				t.Fatal(e)
			}
			page, err := store.PublicStatus(ctx, "pilot", stamp, false)
			if err != nil || len(page.Components) != 1 || !strings.Contains(string(page.Components[0].Windows), "buckets") || strings.Contains(string(page.Components[0].Windows), "latency") {
				t.Fatalf("public history: %v", err)
			}
			if page.Components[0].Freshness != "fresh" {
				t.Fatal("initial sample should be fresh")
			}
			delayed, e := store.PublicStatus(ctx, "pilot", stamp+211000, true)
			if e != nil || len(delayed.Components) != 1 || delayed.Components[0].Freshness != "stale" || *delayed.Components[0].CheckedAt != stamp || delayed.UpdatedAt == page.UpdatedAt {
				t.Fatal("page refresh hid a stale reading", e)
			}
			if _, e := store.pool.Exec(ctx, "UPDATE overline.monitors SET checked=$1 WHERE workspace='pilot'", stamp+211000); e != nil {
				t.Fatal(e)
			}
			resumed, e := store.PublicStatus(ctx, "pilot", stamp+211000, true)
			if e != nil || resumed.Components[0].Freshness != "fresh" {
				t.Fatal("fresh reading not reflected")
			}
		}
		entries, e := store.Radar(ctx)
		if e != nil || len(entries) != tc.public || (tc.public == 1 && entries[0].NextDue != 123456) {
			t.Fatalf("radar %s: %v, %d entries", tc.want, e, len(entries))
		}
		e = ScopedMonitorReads(store.pool, "pilot")(ctx, func(r monitorapi.WorkspaceReader) error {
			rows, e := r.List(ctx, 20)
			if e != nil {
				return e
			}
			detail, e := r.Get(ctx, item.id)
			if e != nil {
				return e
			}
			if len(rows) != 1 || rows[0].Visibility != tc.want || detail.Visibility != tc.want {
				t.Errorf("visibility mismatch for %s", tc.want)
			}
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
}

func checkRadarHistory(t *testing.T, ctx context.Context, store *Store, id string) {
	t.Helper()
	until := time.Now().UnixMilli() - 1000
	_, err := store.pool.Exec(ctx, `INSERT INTO overline.checks(workspace,monitor,time,state,latency,detail)
 SELECT 'pilot',$1,$2::bigint-age::bigint*3600000,state,latency,'private detail'
 FROM (VALUES (0,'operational',100),(0,'degraded',200),(0,'down',NULL),
 (1,'degraded',300),(6,'operational',400),(24,'operational',500),
 (168,'operational',600),(720,'down',NULL),(2160,'operational',800),
 (2161,'operational',900),(2,'pending',900)) s(age,state,latency)`, id, until)
	if err != nil {
		t.Fatal(err)
	}
	err = ScopedMonitorReads(store.pool, "pilot")(ctx, func(r monitorapi.WorkspaceReader) error {
		result, e := r.Analytics(ctx, id, "90d")
		if e != nil {
			return e
		}
		var a struct {
			P95, P99, Min, Max int
			Buckets            []any
		}
		if e = json.Unmarshal(result.(json.RawMessage), &a); e != nil {
			return e
		}
		if a.P95 != 600 || a.P99 != 600 || a.Min != 100 || a.Max != 600 || len(a.Buckets) < 3 {
			t.Errorf("analytics %+v", a)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.radarAt(ctx, until)
	if err != nil || len(items) != 1 {
		t.Fatalf("read history: %v, %d items", err, len(items))
	}
	var windows []struct {
		Days, Total, Passing int
		Until                int64
		Buckets              []struct {
			Slot, Total, Passing int
			Latency              *int
			State                string
		}
	}
	if err := json.Unmarshal(items[0].Windows, &windows); err != nil {
		t.Fatal(err)
	}
	if len(windows) != 4 {
		t.Fatal(string(items[0].Windows))
	}
	for i, tc := range []struct{ days, total, passing, last int }{{1, 6, 5, 23}, {7, 7, 6, 27}, {30, 8, 6, 29}, {90, 9, 7, 89}} {
		w := windows[i]
		if w.Days != tc.days || w.Total != tc.total || w.Passing != tc.passing || w.Until != until || len(w.Buckets) == 0 || w.Buckets[0].Slot != 0 || w.Buckets[len(w.Buckets)-1].Slot != tc.last {
			t.Fatalf("window %+v", w)
		}
	}
	hourly := windows[0].Buckets
	if len(hourly) != 4 || hourly[2].State != "degraded" || hourly[3].State != "down" || hourly[3].Total != 3 || hourly[3].Passing != 2 || hourly[3].Latency == nil || *hourly[3].Latency != 150 {
		t.Fatalf("hourly %+v", hourly)
	}
	if windows[2].Buckets[0].Latency != nil {
		t.Fatal("invented timeout latency")
	}
}
