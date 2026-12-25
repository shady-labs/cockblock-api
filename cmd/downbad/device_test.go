package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestBrowserGrantAndStdio(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	prev := transport.Transport
	t.Cleanup(func() { transport.Transport = prev })
	id := uuid.NewString()
	verifier := strings.Repeat("V", 43)
	token := "dba_" + strings.Repeat("Y", 43)
	env := "https://service.invalid"
	transport.Transport = mock(func(r *http.Request) (int, any) {
		if r.URL.RawQuery != "" || r.Method != "POST" {
			t.Fatal("invalid request")
		}
		if r.URL.Path == "/mcp" {
			if r.Header.Get("Authorization") != "Bearer "+token {
				t.Fatal("wrong bridge grant")
			}
			return 200, object{"jsonrpc": "2.0", "id": 1, "result": object{}}
		}
		if r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected authorization")
		}
		var body object
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["client"] != "mcp" {
			t.Fatal("unexpected login client")
		}
		switch r.URL.Path {
		case "/v1/authorization/start":
			return 200, object{"id": id, "code": "ABCD1234", "verifier": verifier}
		case "/v1/authorization/poll":
			if body["verifier"] != verifier || body["id"] != id {
				t.Fatal("wrong verifier")
			}
			return 200, object{"state": "approve", "token": token, "workspace": "fixture", "expires": 1000}
		default:
			t.Fatal("unexpected login path")
			return 400, nil
		}
	})
	c := client{origin: env}
	result, err := c.browserLogin("mcp", "read", func(link string) {
		if link != env+"/app#developers?request="+id {
			t.Fatal("unsafe authorization link")
		}
	})
	data, _ := json.Marshal(result)
	if err != nil || bytes.Contains(data, []byte(token)) || bytes.Contains(data, []byte(verifier)) {
		t.Fatal("unsafe login output")
	}
	c.token = ""
	if c.loadKey() == nil {
		t.Fatal("assistant credential visible to CLI")
	}
	c.token = "dbk_" + strings.Repeat("X", 43)
	var out bytes.Buffer
	if c.bridge(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), &out) != nil || !json.Valid(out.Bytes()) || bytes.Contains(out.Bytes(), []byte(token)) {
		t.Fatal("unsafe stdio response")
	}
	c.origin = "https://other.invalid"
	if c.bridge(strings.NewReader("{}"), &out) == nil {
		t.Fatal("credential replayed to another origin")
	}
	if _, err = c.run([]string{"logout", "--mcp"}); err != nil {
		t.Fatal(err)
	}
	c.origin = env
	if c.bridge(strings.NewReader("{}"), &out) == nil {
		t.Fatal("logged out grant still available")
	}
}
