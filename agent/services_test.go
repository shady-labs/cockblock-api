package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoundaries(t *testing.T) {
	for _, target := range []string{"http://example.com", "http://169.254.169.254", "http://8.8.8.8", "http://user@localhost", "http://localhost/?secret", "tcp://10.0.0.1", "tcp://10.0.0.1:65536", "file:///etc/passwd"} {
		if _, err := parseCheck("demo " + target); err == nil {
			t.Fatal(target)
		}
	}
	for _, target := range []string{"tcp://192.168.1.1:443", "http://localhost", "https://[::1]/health", "http://172.16.0.1:3000"} {
		if _, err := parseCheck("demo " + target); err != nil {
			t.Fatal(target)
		}
	}
}
func TestLocalServices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/fail", 302)
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	dir := t.TempDir()
	checks := "web " + server.URL + "/health\nport tcp://" + server.Listener.Addr().String() + "\nfail " + server.URL + "/fail\nredirect " + server.URL + "/redirect"
	if err := os.WriteFile(filepath.Join(dir, "checks"), []byte(checks), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "docker")
	if err := os.WriteFile(path, []byte("web\trunning\tUp 8 minutes (healthy)\ncache\trunning\tUp 1 day (unhealthy)\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got := collectServices(dir)
	if got.Config != "ok" || got.Docker != "ok" || len(got.Checks) != 4 || !got.Checks[0].Up || !got.Checks[1].Up || got.Checks[2].Up || got.Checks[3].Code != 302 || got.Containers[1].Health != "unhealthy" {
		t.Fatal(got)
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "127.0.0.1") {
		t.Fatal("target leaked")
	}
	past := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	if collectServices(dir).Docker != "stale" {
		t.Fatal("stale snapshot")
	}
}
