package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type mock func(*http.Request) (int, any)

func (m mock) RoundTrip(r *http.Request) (*http.Response, error) {
	code, data := m(r)
	b, err := json.Marshal(data)
	return &http.Response{Header: http.Header{"Location": []string{"https://example.invalid/"}}, StatusCode: code, Body: io.NopCloser(strings.NewReader(string(b)))}, err
}

func fixture(t *testing.T, fn mock) *client {
	t.Helper()
	token := "dbk_" + strings.Repeat("X", 43)
	original := transport.Transport
	t.Cleanup(func() { transport.Transport = original })
	transport.Transport = mock(func(r *http.Request) (int, any) {
		expected := "Bearer " + token
		if r.URL.Path == "/health" {
			expected = ""
		}
		if r.Header.Get("Authorization") != expected || r.URL.Host != "service.invalid" {
			t.Fatal("unexpected origin or authorization")
		}
		return fn(r)
	})
	return &client{"https://service.invalid", token}
}

func TestNoCredentialReplay(t *testing.T) {
	for _, value := range []string{"http://example.com", "https://user@example.org", "http://localhost.evil.local", "https://example.org/app", "https://example.org?q=secret"} {
		t.Setenv("DOWNBAD_URL", value)
		if _, err := apiOrigin(); err == nil {
			t.Fatal(value)
		}
	}
	calls := 0
	c := fixture(t, func(r *http.Request) (int, any) { calls++; return 307, object{"error": "untrusted"} })
	if _, err := c.get("/v1/workspace"); err == nil || calls != 1 || strings.Contains(err.Error(), "untrusted") {
		t.Fatal(err, calls)
	}
	c.token = "unscoped"
	if _, err := c.get("/v1/workspace"); err == nil || calls != 1 {
		t.Fatal("accepted wrong token")
	}
}

func TestCommands(t *testing.T) {
	calls := []string{}
	c := fixture(t, func(r *http.Request) (int, any) {
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		if r.Method == "POST" {
			var obj object
			if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
				t.Fatal(err)
			}
			switch r.URL.Path {
			case "/v1/incidents":
				if obj["published"] != false || obj["state"] != "investigating" {
					t.Fatal(obj)
				}
			case "/v1/monitors":
				if obj["target"] != "https://example.org/" || obj["type"] != "http" {
					t.Fatal(obj)
				}
			case "/v1/deployments":
				if obj["environment"] != "production" || obj["commit"] != "abc123" {
					t.Fatal(obj)
				}
			}
		}
		return 200, object{"items": []object{{"id": "123", "status": "up"}}}
	})
	for _, tc := range [][2]string{
		{"health", "GET /health"}, {"status", "GET /v1/monitors"}, {"monitors list", "GET /v1/monitors"},
		{"monitors create https://example.org", "POST /v1/monitors"}, {"monitors history abc --range 7d", "GET /v1/monitors/abc/analytics?range=7d"},
		{"servers inspect 123", "GET /v1/servers"}, {"incidents list", "GET /v1/incidents"}, {"incidents create --title Outage --message Checking", "POST /v1/incidents"},
		{"deployments record --environment production --commit abc123", "POST /v1/deployments"}, {"status-pages list", "GET /v1/status-page"},
	} {
		if _, err := c.run(strings.Fields(tc[0])); err != nil || calls[len(calls)-1] != tc[1] {
			t.Fatal(tc, err, calls)
		}
	}
	n := len(calls)
	for _, cmd := range []string{"apply", "apply --dry-run --yes", "monitors history ../admin", "monitors history ab --range invalid", "servers delete a", "incidents create --title X", "monitors create https://user@example.org"} {
		if _, err := c.run(strings.Fields(cmd)); err == nil || len(calls) != n {
			t.Fatal(cmd)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := initConfig(); err != nil {
		t.Fatal(err)
	}
	if _, err := initConfig(); err == nil {
		t.Fatal("overwrote configuration")
	}
	if _, err := (&client{}).run([]string{"validate"}); err != nil {
		t.Fatal(err)
	}
	for _, yaml := range []string{example + "---\n" + example, example + "unknown: 1", example + "version: 1", example + "  - name: Website\n    tcp: example.org:443", strings.Replace(example, "120s", "2s", 1), strings.Replace(example, "example.com", "127.0.0.1", 1), "version: 1\nalerts: [{name: test, event: both, url_env: DOWNBAD_TOKEN}]"} {
		if _, err := parse([]byte(yaml)); err == nil {
			t.Fatal(yaml)
		}
	}
}

func TestPlanAndApply(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DOWNBAD_WEBHOOK_OPS", "https://example.org/secret-value")
	configText := example + `workspace: demo
status_page: {title: Uptime, theme: graphite}
alerts: [{name: Ops, event: both, url_env: DOWNBAD_WEBHOOK_OPS}]
`
	if err := os.WriteFile(filename, []byte(configText), 0600); err != nil {
		t.Fatal(err)
	}
	monitors := []object{{"id": "abc", "name": "Unmanaged"}}
	hooks := []object{}
	page := object{"title": "Initial"}
	writes := 0
	c := fixture(t, func(r *http.Request) (int, any) {
		var body object
		if r.Method != "GET" {
			writes++
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/workspace":
			return 200, object{"slug": "demo"}
		case "GET /v1/monitors":
			return 200, object{"items": monitors}
		case "GET /v1/status-page":
			return 200, page
		case "GET /v1/webhooks":
			return 200, object{"items": hooks}
		case "POST /v1/monitors":
			body["id"] = "def"
			monitors = append(monitors, body)
		case "POST /v1/webhooks":
			if body["url"] != os.Getenv("DOWNBAD_WEBHOOK_OPS") {
				t.Fatal("missing webhook")
			}
			delete(body, "url")
			body["enabled"] = true
			hooks = append(hooks, body)
		case "PATCH /v1/status-page":
			page = body
		case "PATCH /v1/monitors/def":
			if len(body) != 1 || body["intervalSeconds"] != float64(240) {
				t.Fatal(body)
			}
		default:
			t.Fatal("unexpected call", r.Method, r.URL.Path)
		}
		return 200, body
	})
	for _, tc := range []struct {
		cmd    string
		writes int
	}{{"plan", 0}, {"apply --dry-run", 0}, {"apply --yes", 3}, {"apply --yes", 3}} {
		got, err := c.run(strings.Fields(tc.cmd))
		data, _ := json.Marshal(got)
		if err != nil || writes != tc.writes || strings.Contains(string(data), "secret-value") {
			t.Fatal(tc, err, writes)
		}
	}
	cfg, err := parse([]byte(configText))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Workspace = "other"
	if _, err = c.reconcile(cfg, true); err == nil || writes != 3 {
		t.Fatal("workspace mismatch")
	}
	cfg.Workspace = "demo"
	cfg.Monitors[0].Interval = "240s"
	if _, err = c.reconcile(cfg, true); err == nil || writes != 3 {
		t.Fatal("implicit update")
	}
	cfg.Monitors[0].ID = "def"
	if _, err = c.reconcile(cfg, true); err != nil || writes != 4 {
		t.Fatal(err, writes)
	}
}

func TestReplacementRequiresExactConsent(t *testing.T) {
	old := "https://example.org/private"
	cfg := config{Monitors: []monitor{{ID: "abc", Name: "API", URL: "https://example.net/next"}}}
	current := object{"id": "abc", "name": "API", "type": "http", "target": old, "freshness": "pending"}
	writes := 0
	c := fixture(t, func(r *http.Request) (int, any) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/workspace":
			return 200, object{"slug": "sample"}
		case "GET /v1/monitors":
			return 200, object{"items": []object{current}}
		case "PATCH /v1/monitors/abc":
			var body object
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["expectedTarget"] != old || body["replaceTarget"] != true {
				t.Fatal("missing target confirmation")
			}
			current["target"] = body["target"]
			writes++
			return 200, current
		}
		t.Fatal("unknown operation")
		return 400, nil
	})
	if _, err := c.reconcile(cfg, true); err == nil || writes != 0 {
		t.Fatal("unattended replacement")
	}
	plan, e := c.reconcile(cfg, false)
	raw, _ := json.Marshal(plan)
	if e != nil || strings.Contains(string(raw), "private") || !strings.Contains(string(raw), "erases checks and server links") {
		t.Fatal("unsafe plan", e)
	}
	cfg.Monitors[0].ReplaceFrom = old
	for range 2 {
		if _, err := c.reconcile(cfg, true); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatal("repeated replacement")
	}
}
