package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func TestDeveloperPermissions(t *testing.T) {
	for operation, want := range map[string]string{
		"GET /v1/workspace":               "workspace",
		"GET /v1/servers/a/history":       "servers:read",
		"POST /v1/servers":                "",
		"POST /v1/agent/claim":            "",
		"GET /v1/incidents":               "incidents:read",
		"POST /v1/incidents/x/updates":    "incidents:write",
		"GET /v1/status-page/components":  "status:read",
		"PATCH /v1/status-page":           "status:write",
		"POST /v1/deployments":            "deployments:write",
		"GET /v1/deliveries":              "alerts:read",
		"POST /v1/webhooks":               "alerts:write",
		"GET /v1/monitors/a/analytics":    "monitors:read",
		"DELETE /v1/monitors/a":           "",
		"POST /v1/monitors/a/check":       "monitors:write",
		"POST /v1/developers":             "",
		"GET /v1/monitors/../servers":     "",
		"GET /v1/monitors%2F..%2Fservers": "",
		"GET /admin/overview":             "",
	} {
		method, path, _ := strings.Cut(operation, " ")
		if got := developerPermission(method, path); got != want {
			t.Errorf("%s permission %q want %q", operation, got, want)
		}
	}
	for _, header := range [][]string{{""}, {"null"}, {"https://cockblock.vercel.app.example.org"}, {"https://cockblock.vercel.app", "https://bad.example"}} {
		if validMCPOrigin(header, "") {
			t.Error("accepted incorrect origin")
		}
	}
	for _, header := range [][]string{nil, {"https://overline-pilot.vercel.app"}, {"https://cockblock.vercel.app"}, {"http://localhost:3000"}} {
		if !validMCPOrigin(header, "http://localhost:3000") {
			t.Error("valid origin rejected")
		}
	}
}

func TestDeveloperLifecycle(t *testing.T) {
	ctx := t.Context()
	var target string
	connect := func(name string) *postgres.Store {
		t.Helper()
		raw := os.Getenv(name)
		if raw == "" {
			t.Skip("requires disposable runtime and admin fixture")
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || u.Path != "/cockblock_go_test" || u.RawQuery != "" {
			t.Fatal("expected disposable loopback database")
		}
		if target != "" && target != u.Host+u.Path {
			t.Fatal("test database mismatch")
		}
		target = u.Host + u.Path
		s, err := postgres.Open(ctx, raw, os.Getenv("OVERLINE_DATABASE_CA"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	s := connect("OVERLINE_GO_TEST_DATABASE_URL")
	admin := connect("TEST_ADMIN_URL").Pool()
	const origin = "http://localhost:3000"
	router, err := New(s, nil, origin, "", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	issue := func() string {
		var b [32]byte
		rand.Read(b[:])
		return base64.RawURLEncoding.EncodeToString(b[:])
	}
	hash := func(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }
	now := time.Now().UnixMilli()
	owner, other := "dev-"+uuid.NewString()[:8], "dev-"+uuid.NewString()[:8]
	first, second, legacy := issue(), issue(), "ovl_"+issue()
	defer exec("DELETE FROM overline.workspaces WHERE slug IN ($1,$2)", owner, other)
	defer exec("DELETE FROM overline.app_users WHERE id IN ($1,$2)", owner, other)
	defer exec("DELETE FROM overline.admin_audit WHERE actor=$1", owner)
	for id, session := range map[string]string{owner: first, other: second} {
		workspaceToken := issue()
		if id == owner {
			workspaceToken = legacy
		}
		exec("INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES($1,$2,$1,$3)", id, hash(workspaceToken), now)
		exec("INSERT INTO overline.app_users(id,handle,name,created) VALUES($1,$1,$1,$2)", id, now)
		exec("INSERT INTO overline.app_members(user_id,workspace,joined) VALUES($1,$1,$2)", id, now)
		exec("INSERT INTO overline.app_sessions(token_hash,user_id,workspace,expires) VALUES($1,$2,$2,$3)", hash(session), id, now+(7*24*time.Hour).Milliseconds())
	}
	checkServingRole(t, s)
	code, expired, foreign := "ovi_"+issue(), "ovi_"+issue(), uuid.NewString()
	const seedHost = "INSERT INTO overline.servers(workspace,id,name,token_hash,created) VALUES($1,$2,'Fixture',$3,$4)"
	exec(seedHost, owner, uuid.NewString(), hash(code), now)
	exec(seedHost, owner, uuid.NewString(), hash(expired), now-3600000)
	exec(seedHost, other, foreign, hash("ova_"+issue()), now)
	checkEnrollment(t, s, router, owner, other, code, expired, foreign)
	request := func(method, path, session, key, body, from string, status int, expected ...string) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "overline-session", Value: session})
		}
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		if from != "" {
			r.Header.Set("Origin", from)
		}
		w := httptest.NewRecorder()
		for _, slug := range expected {
			r.Header.Add("X-Downbad-Workspace", slug)
		}
		router.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d want %d", method, path, w.Code, status)
		}
		return w.Body.String()
	}
	checkAgentUpdates(t, router, request, exec, owner, other, first, second, legacy)
	const path = "/app/api/developers"
	const config = `{"name":"test","scopes":["monitors:read","deployments:write","deployments:read"],"expiresInDays":1}`
	request("GET", path, first, "", "", origin, 200, owner)
	request("GET", path, first, "", "", origin, 403, other)
	request("GET", path, first, "", "", origin, 403, owner, other)
	request("POST", path, first, "", config, origin, 403, other)
	switched := owner + "-extra"
	exec("INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES($1,$2,$1,$3)", switched, hash(issue()), now)
	defer exec("DELETE FROM overline.workspaces WHERE slug=$1", switched)
	exec("INSERT INTO overline.app_members(user_id,workspace,joined) VALUES($1,$2,$3)", owner, switched, now)
	exec("UPDATE overline.app_sessions SET workspace=$1 WHERE token_hash=$2", switched, hash(first))
	request("POST", path, first, "", config, origin, 403, owner)
	request("GET", "/app/api/workspace", first, "", "", origin, 403, owner)
	exec("UPDATE overline.app_sessions SET workspace=$1 WHERE token_hash=$2", owner, hash(first))
	exec("DELETE FROM overline.app_members WHERE user_id=$1 AND workspace=$2", owner, switched)
	request("POST", path, "", "", config, origin, 401)
	request("POST", path, first, "", config, "https://unexpected.example", 403)
	request("POST", path, first, "", strings.Replace(config, "monitors:read", "admin:write", 1), origin, 400)
	exec("INSERT INTO overline.platform_admins(user_id,granted) VALUES($1,$2)", owner, now-1000)
	visit := uuid.NewString()
	exec("INSERT INTO overline.admin_visits(id,session_hash,actor,workspace,expires) VALUES($1,$2,$3,$4,$5)", visit, hash(first), owner, other, now+60000)
	request("GET", "/admin/workspace/"+visit+"/api/workspace", first, "", "", origin, 200)
	request("POST", "/admin/workspace/"+visit+"/api/developers", first, "", config, origin, 404)
	request("GET", "/admin/workspace/"+visit+"/api/developers", first, "", "", origin, 404)
	var issued struct {
		Token string
		Key   struct {
			ID     string
			Scopes []string
		}
	}
	raw := request("POST", path, first, "", config, origin, 201)
	if json.Unmarshal([]byte(raw), &issued) != nil || !developerBearer.MatchString("Bearer "+issued.Token) || len(issued.Key.Scopes) != 3 {
		t.Fatal("invalid credential response")
	}
	key, id := issued.Token, issued.Key.ID
	request("POST", "/v1/developers", "", key, config, origin, 403)
	request("GET", path, "", key, "", origin, 401)
	request("GET", "/v1/monitors", "", legacy, "", "", 200)
	request("GET", "/v1/monitors", "", key, "", "", 200)
	request("POST", "/v1/monitors", "", key, "{}", "", 403)
	request("GET", "/v1/servers", "", key, "", "", 403)
	request("POST", "/v1/servers", "", key, "{}", "", 403)
	request("DELETE", "/v1/monitors/a", "", key, "", "", 403)
	request("GET", "/admin/overview", "", key, "", "", 401)
	request("POST", "/mcp", "", legacy, "{}", "", 401)
	request("POST", "/mcp", "", key, "{}", "https://unexpected.example", 403)
	call := request("POST", "/mcp", "", key, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_monitors","arguments":{}}}`, "", 200)
	if !strings.Contains(call, `"result"`) || strings.Contains(call, `"isError":true`) {
		t.Fatal("scoped MCP tool failed")
	}
	request("POST", "/v1/deployments", "", key, `{"environment":"dev","commit":"nope"}`, "", 400)
	request("POST", "/v1/deployments", "", key, `{"environment":"production","commit":"0CFFEE"}`, "", 201)
	if data := request("GET", "/v1/deployments", "", key, "", "", 200); !strings.Contains(data, "0cffee") {
		t.Fatal("missing deployment")
	}
	if data := request("GET", path, first, "", "", "", 200); strings.Contains(data, key) || strings.Contains(data, hash(key)) || !strings.Contains(data, "0cffee") || !strings.Contains(data, "MCP request") || !strings.Contains(data, `"scopes":[`) {
		t.Fatal("unsafe or incomplete key overview")
	}
	if data := request("GET", path, second, "", "", "", 200); strings.Contains(data, id) || strings.Contains(data, "0cffee") {
		t.Fatal("cross-workspace developer data")
	}
	request("DELETE", path+"/"+id, second, "", "", origin, 404)
	exec("UPDATE overline.app_users SET suspended=true WHERE id=$1", owner)
	request("GET", "/v1/workspace", "", key, "", "", 401)
	exec("UPDATE overline.app_users SET suspended=false WHERE id=$1", owner)
	exec("UPDATE overline.developer_keys SET requests=120,window_start=$2 WHERE workspace=$1", owner, now)
	request("GET", "/v1/workspace", "", key, "", "", 429)
	exec("UPDATE overline.developer_keys SET window_start=0,created=0,expires=1 WHERE workspace=$1", owner)
	request("GET", "/v1/workspace", "", key, "", "", 401)
	exec("UPDATE overline.developer_keys SET expires=$2 WHERE workspace=$1", owner, now+60000)
	request("GET", "/v1/workspace", "", key, "", "", 200)
	// Use the real CLI against the in-process router and an isolated home.
	server := httptest.NewServer(router)
	defer server.Close()
	cli := filepath.Join(t.TempDir(), "downbad")
	if err := osexec.CommandContext(ctx, "go", "build", "-o", cli, "../../cmd/downbad").Run(); err != nil {
		t.Fatal(err)
	}
	checkCLI := func(token string, want bool) {
		t.Helper()
		cmd := osexec.CommandContext(ctx, cli, "monitors", "list", "--json")
		cmd.Env = []string{"HOME=" + t.TempDir(), "DOWNBAD_URL=" + server.URL, "DOWNBAD_TOKEN=" + token}
		out, err := cmd.CombinedOutput()
		text := string(out)
		if (err == nil) != want || strings.Contains(text, token) || strings.Contains(text, other) || strings.Contains(text, owner) != want {
			t.Fatal("CLI scope or revocation mismatch")
		}
	}
	defer exec("DELETE FROM overline.monitors WHERE workspace IN ($1,$2)", owner, other)
	monitorID := uuid.NewString()
	for _, slug := range []string{owner, other} {
		exec("INSERT INTO overline.monitors(workspace,id,name,kind,target,period,timeout,slow,threshold,published,created,due) VALUES($1,$2,$1,'http','https://example.invalid',120,8,500,2,false,0,123456)", slug, monitorID)
	}
	checkDashboardLinks(t, request, exec, owner, other, first, second, legacy, key, monitorID, visit)
	checkEmailAlerts(t, request, exec, owner, other, first, second, legacy, key, monitorID, visit, foreign, s.Pool())
	const list = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_monitors","arguments":{}}}`
	scoped := func(token string) {
		t.Helper()
		for _, body := range []string{request("GET", "/v1/monitors", "", token, "", "", 200), request("POST", "/mcp", "", token, list, "", 200)} {
			if !strings.Contains(body, owner) || strings.Contains(body, other) {
				t.Fatal("unexpected tenant in monitor list")
			}
		}
		checkCLI(token, true)
	}
	scoped(key)
	if err := json.Unmarshal([]byte(request("POST", path, first, "", config, origin, 201)), &issued); err != nil || issued.Token == key || issued.Token == "" {
		t.Fatal("rotation failed")
	}
	scoped(issued.Token)
	request("DELETE", path+"/"+id, first, "", "", origin, 204)
	request("GET", "/v1/workspace", "", key, "", "", 401)
	request("POST", "/mcp", "", key, list, "", 401)
	checkCLI(key, false)
	scoped(issued.Token)
	checkAssistant(t, request, exec, owner, other, first, second, monitorID)
}
