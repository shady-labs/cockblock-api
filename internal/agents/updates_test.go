package agents

import (
	"strings"
	"testing"
)

func TestAgentBuild(t *testing.T) {
	const valid = `{"version":"v1.4.0","kind":"windows"}`
	if got, err := agentBuild(nil); err != nil || len(got) != 0 {
		t.Fatal("legacy report lost compatibility")
	}
	if got, err := agentBuild([]string{valid}); err != nil || got["version"] != "v1.4.0" {
		t.Fatal("valid version rejected")
	}
	for _, headers := range [][]string{
		{""}, {valid, valid}, {strings.Repeat(" ", 256) + valid},
		{`{"kind":"windows"}`}, {`{"version":"v1.4.0","kind":"freeform"}`},
		{`{"version":"v1.4.0","kind":"windows","command":"run"}`},
		{`{"version":"v1.4.0-beta.1","kind":"linux"}`},
	} {
		if _, err := agentBuild(headers); err == nil {
			t.Errorf("accepted %q", headers)
		}
	}
}

func TestHelperStatus(t *testing.T) {
	for _, platform := range []string{"linux", "docker", "windows", "macos"} {
		for _, state := range []string{"idle", "checking", "current", "available", "scheduled", "updating", "failed", "rolled_back"} {
			if err := validateStatus(object{"kind": platform, "state": state, "managed": true, "latest": "v1.4.0", "checkedAt": float64(1234567890000), "updatedAt": float64(0), "checkId": float64(0)}); err != nil {
				t.Fatalf("rejected %s %s", platform, state)
			}
		}
	}
	for key, bad := range (object{"managed": "true", "state": "unknown", "kind": "x", "latest": "release", "checkedAt": 1.3, "updatedAt": float64(-1), "checkId": float64(253402300800000), "version": "v1.4.0", "automatic": true, "command": "x", "url": "https://example.org", "error": "private"}) {
		status := object{"managed": false, "state": "idle", "kind": "docker"}
		status[key] = bad
		if err := validateStatus(status); err == nil {
			t.Errorf("accepted invalid %s", key)
		}
	}
}

func TestUpdatePolicy(t *testing.T) {
	for _, window := range []string{"", "12:10-12:15", "23:59-00:04", "12:00-11:59"} {
		if !validWindow(window) {
			t.Errorf("invalidated %s", window)
		}
	}
	for _, window := range []string{"1:00-02:00", "02:00-24:00", "02:60-03:00", "02:00-02:00", "12:10-12:14", "23:59-00:03", "00:10-00:15 UTC"} {
		if validWindow(window) {
			t.Errorf("accepted %s", window)
		}
	}
	p := updatePolicy{Automatic: true}
	const now = 1000000
	for _, pin := range []string{"", "v1.9.2", "v1.10.0", "v2.0.0"} {
		if err := p.apply(object{"automatic": true, "pin": pin, "windowUTC": ""}, "v1.9.2", now); err != nil {
			t.Errorf("rejected pin %s", pin)
		}
	}
	for _, pin := range []string{"v1.8.99", "v1.9.1", "v0.99.0", "v1.09.3", "v1.9", "v1.9.3+meta", "1.9.3", "https://example.org", "v1000000.0.0"} {
		if err := p.apply(object{"automatic": true, "pin": pin, "windowUTC": ""}, "v1.9.2", now); err == nil {
			t.Errorf("accepted pin %s", pin)
		}
	}
	for _, bad := range []object{{"automatic": false}, {"check": false}, {"check": true, "pin": ""}, {"automatic": true, "windowUTC": "", "pin": "", "url": "https://example.org"}, {"automatic": false, "pin": "", "windowUTC": "12:00-12:04"}} {
		if err := p.apply(bad, "v1.9.2", now); err == nil {
			t.Error("accepted invalid policy")
		}
	}
	if p.Pin != "v2.0.0" {
		t.Fatal("rejected policy changed pin")
	}
	check := object{"check": true}
	if p.apply(check, "", now) != nil || p.apply(check, "", now+59999) == nil || p.apply(check, "", now+60000) != nil || p.CheckID != now+60000 {
		t.Fatal("check debounce failed")
	}
}
