package postgres

import (
	"context"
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
