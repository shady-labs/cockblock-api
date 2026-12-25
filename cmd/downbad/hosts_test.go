package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestHostPlans(t *testing.T) {
	t.Chdir(t.TempDir())
	const raw = "version: 2\nworkspace: demo\nservers: [{server: one, revision: 1, docker: true, checks: [{ref: cache, protocol: tcp}]}]"
	for _, bad := range []string{strings.Replace(raw, "2", "1", 1), strings.Replace(raw, "cache", "192.168.1.1", 1), strings.Replace(raw, "tcp", "udp", 1), strings.Replace(raw, "ref:", "url:", 1)} {
		if _, err := parse([]byte(bad)); err == nil {
			t.Fatal("unsafe config")
		}
	}
	cfg, err := parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	docker := "off"
	c := fixture(t, func(r *http.Request) (int, any) {
		if r.Method != "GET" {
			t.Fatal("unexpected write")
		}
		if r.URL.Path == "/v1/workspace" {
			return 200, object{"slug": "demo"}
		}
		return 200, object{"items": []object{{"id": "one", "history": []object{{"services": object{"docker": docker}}}}}}
	})
	if _, err = c.reconcile(cfg, true); err == nil {
		t.Fatal("docker missing")
	}
	docker = "ok"
	for i, apply := range []bool{false, true, true} {
		v, e := c.reconcile(cfg, apply)
		if e != nil {
			t.Fatal(e)
		}
		if (len(v.(object)["changes"].([]change)) == 0) != (i == 2) {
			t.Fatal(v)
		}
		if _, e = os.Stat("downbad-host-one-1.json"); (e == nil) != apply {
			t.Fatal("unexpected file")
		}
	}
	cfg.Servers[0].Docker = false
	if _, err = c.reconcile(cfg, true); err == nil {
		t.Fatal("changed revision accepted")
	}
}
