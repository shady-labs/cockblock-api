package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"github.com/shady-labs/cockblock-api/internal/service"
	"github.com/shady-labs/cockblock-api/internal/worker"
)

func TestWorkspaceLifecycle(t *testing.T) {
	raw := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	u, e := url.Parse(raw)
	if e != nil || !strings.HasPrefix(u.Path, "/cockblock_go_test") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") || u.RawQuery != "" {
		t.Fatal("expected local test database")
	}
	t.Setenv("OVERLINE_DATABASE_URL", raw)
	db, e := postgres.Open(t.Context(), raw, os.Getenv("OVERLINE_DATABASE_CA"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	slug := "test-" + uuid.NewString()[:10]
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, query := range []string{"DELETE FROM overline.servers WHERE workspace=$1", "DELETE FROM overline.monitors WHERE workspace=$1", "DELETE FROM overline.workspaces WHERE slug=$1"} {
			if _, e := db.Pool().Exec(ctx, query, slug); e != nil {
				t.Error(e)
			}
		}
	}()
	provision := func(args ...string) string {
		var out bytes.Buffer
		if e := run(args, &out); e != nil {
			t.Fatal(e)
		}
		var result map[string]string
		if json.Unmarshal(out.Bytes(), &result) != nil || result["workspace"] != slug || !strings.HasPrefix(result["apiKey"], "ovl_") {
			t.Fatal("invalid provisioning response")
		}
		return result["apiKey"]
	}
	api, e := service.New(db, worker.New(db.Pool()), "https://localhost:3443", "fixture", slog.Default())
	if e != nil {
		t.Fatal(e)
	}
	request := func(method, path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		return w
	}
	call := func(method, path, key, body string, status int) map[string]any {
		t.Helper()
		w := request(method, path, key, body)
		if w.Code != status {
			t.Fatalf("%s %s got %d want %d", method, strings.Split(path, "/")[1], w.Code, status)
		}
		var result map[string]any
		if status < 300 && status != 204 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal("invalid JSON")
		}
		return result
	}
	old := provision("create", slug, "Test")
	call("GET", "/v1/workspace", old, "", 200)
	key := provision("rotate", slug)
	call("GET", "/v1/workspace", old, "", 401)
	call("GET", "/v1/workspace", key, "", 200)
	for _, invalid := range []string{"", old} {
		rejected := request("GET", "/v1/monitors?recentChecks=0", invalid, "")
		if rejected.Code != 401 || rejected.Header().Get("WWW-Authenticate") == "" || !strings.Contains(rejected.Body.String(), "workspace API key") {
			t.Fatal("authorization must precede query validation")
		}
	}
	call("GET", "/v1/monitors?recentChecks=0", key, "", 400)
	call("GET", "/v1/monitors?recentChecks=1", key, "", 200)
	call("GET", "/app/api/monitors", key, "", 401)
	call("GET", "/app/auth/session", "", "", 200)
	call("GET", "/admin/overview", "", "", 401)
	call("POST", "/internal/tick", "wrong", "", 404)
	call("GET", "/status/"+slug, "", "", 404)
	call("PATCH", "/v1/status-page", key, `{"enabled":true}`, 200)
	beat := call("POST", "/v1/monitors", key, `{"name":"Backup","type":"heartbeat","published":true}`, 201)
	call("POST", beat["heartbeatPath"].(string), "", "", 204)
	page := call("GET", "/status/"+slug+"/data", "", "", 200)
	if len(page["components"].([]any)) != 1 {
		t.Fatal("missing public monitor")
	}
	machine := call("POST", "/v1/servers", key, `{"name":"test","install":true}`, 201)
	claims := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { claims <- request("POST", "/v1/agent/claim", machine["code"].(string), "") }()
	}
	a, b := <-claims, <-claims
	if a.Code == 401 {
		a, b = b, a
	}
	if a.Code != 200 || b.Code != 401 {
		t.Fatal("expected exactly one claim")
	}
	token := strings.TrimSpace(a.Body.String())
	sample := `{"kernel":"11","os":"windows","arch":"amd64","cores":8,"uptime":111,"cpu":32,"memory":100,"memoryUsed":20,"disk":100,"diskUsed":55,"rx":9,"tx":4}`
	call("POST", "/v1/agent/report", token, sample, 204)
	call("POST", "/v1/agent/report", token, sample, 429)
	call("DELETE", "/v1/servers/"+machine["id"].(string), key, "", 204)
	call("POST", "/v1/agent/report", token, sample, 401)
}
