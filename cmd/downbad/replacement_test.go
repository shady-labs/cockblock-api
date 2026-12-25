package main

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/shady-labs/cockblock-api/internal/features"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

// Route the CLI through the real monitor handlers with a disposable workspace.
// Authentication is covered separately by service.TestDeveloperLifecycle.
func TestReplacementDatabase(t *testing.T) {
	dsn := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires a disposable local fixture")
	}
	loc, err := url.Parse(dsn)
	if err != nil || loc.Hostname() != "127.0.0.1" || loc.Path != "/cockblock_go_test" {
		t.Fatal("need loopback fixture")
	}
	ctx := t.Context()
	store, err := postgres.Open(ctx, dsn, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	slug := "plan-" + uuid.NewString()[:8]
	id := uuid.NewString()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, e := store.Pool().Exec(ctx, sql, append([]any{slug}, args...)...); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO overline.workspaces(slug,name,token_hash,created) VALUES($1,$1,$1,0)")
	defer exec("DELETE FROM overline.workspaces WHERE slug=$1")
	exec(`INSERT INTO overline.monitors(workspace,id,name,kind,target,period,timeout,slow,threshold,published,created,due) VALUES($1,$2,'API','http','https://old.example.com/',120,8,500,2,false,0,0)`, id)
	defer exec("DELETE FROM overline.monitors WHERE workspace=$1")
	exec(`INSERT INTO overline.checks(workspace,monitor,time,state,detail) VALUES($1,$2,0,'operational','test')`, id)
	writes := 0
	c := fixture(t, func(r *http.Request) (int, any) {
		if r.URL.Path == "/v1/workspace" {
			return 200, object{"slug": slug}
		}
		if r.Method != "GET" {
			writes++
		}
		w := httptest.NewRecorder()
		features.Serve(w, r, store.Pool(), slug)
		var body object
		if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
			t.Fatal(e)
		}
		return w.Code, body
	})
	t.Chdir(t.TempDir())
	cfg := "version: 1\nmonitors:\n  - name: API\n    id: " + id + "\n    url: https://new.example.com\n"
	if e := os.WriteFile(filename, []byte(cfg), 0600); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{{"plan"}, {"apply", "--dry-run"}} {
		if _, e := c.run(args); e != nil || writes != 0 {
			t.Fatal("unexpected dry-run", e)
		}
	}
	if _, e := c.run([]string{"apply", "--yes"}); e == nil || writes != 0 {
		t.Fatal("missing confirmation")
	}
	if e := os.WriteFile(filename, []byte(cfg+"    replace_from: https://old.example.com/\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if _, e := c.run(strings.Fields("apply --yes")); e != nil || writes != 1 {
			t.Fatal("replacement failed", e, writes)
		}
	}
}
