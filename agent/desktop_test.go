//go:build windows || darwin

package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDesktopEnrollment(t *testing.T) {
	code := "ovi_" + strings.Repeat("a", 43)
	token := "ova_" + strings.Repeat("b", 43)
	claimed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent/claim" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+code || claimed {
			w.WriteHeader(401)
			return
		}
		claimed = true
		w.Write([]byte(token))
	}))
	defer srv.Close()
	parse := func(e enrollment) (enrollment, error) {
		b, _ := json.Marshal(e)
		return parseInput(strings.NewReader(base64.StdEncoding.EncodeToString(b) + "\r\n"))
	}
	in := enrollment{srv.URL, true, code, "web http://127.0.0.1:3000/health"}
	got, err := parse(in)
	if err != nil || got != in {
		t.Fatal("enrollment parse")
	}
	c, err := claim(got)
	if err != nil || c.Token != token || c.Origin != srv.URL || !c.Docker {
		t.Fatal("claim failed")
	}
	if _, err = claim(got); err == nil {
		t.Fatal("reused claim")
	}
	in.Checks = "public https://example.com"
	if _, err = parse(in); err == nil {
		t.Fatal("public check accepted")
	}
	for _, bad := range []string{"http://example.com", "https://x.example/path", "https://user@example.org", "https://example.org?x=1"} {
		if validOrigin(bad) {
			t.Error("invalid origin", bad)
		}
	}
}

func TestDesktopHost(t *testing.T) {
	a, err := readCounters()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	b, err := readCounters()
	if err != nil {
		t.Fatal(err)
	}
	s, err := measure(a, b, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if s.CPU < 0 || s.CPU > 100 || s.Memory == 0 || s.MemoryUsed > s.Memory || s.Disk == 0 || s.DiskUsed > s.Disk || s.Cores < 1 || s.OS == "" || s.Kernel == "" {
		t.Fatal("invalid host report")
	}
}
