package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func checkAgentUpdates(t *testing.T, router http.Handler, request assistantRequest, exec func(string, ...any), owner, other, first, second, legacy string) {
	t.Helper()
	const origin = "http://localhost:3000"
	const servers = "/app/api/servers"
	const helper = "/v1/agent/updates"
	const reporter = "/v1/agent/report"
	const sample = `{"os":"linux","kernel":"6","arch":"amd64","cores":8,"uptime":1234,"cpu":40,"memory":9000,"memoryUsed":500,"disk":1024,"diskUsed":60,"rx":1,"tx":1}`
	const state = `{"managed":true,"kind":"linux","state":"current","latest":"v1.4.0","checkedAt":123}`
	const settings = `{"automatic":false,"pin":"v1.4.0","windowUTC":"23:59-00:04"}`
	const check = `{"check":true}`
	var machine struct{ ID, Token string }
	raw := request("POST", servers, first, "", `{"name":"Lifecycle"}`, origin, 201, owner)
	if json.Unmarshal([]byte(raw), &machine) != nil || machine.ID == "" || machine.Token == "" {
		t.Fatal("missing host credentials")
	}
	host := servers + "/" + machine.ID
	updates := host + "/updates"
	token := machine.Token
	read := func() map[string]any {
		t.Helper()
		var got map[string]any
		raw := request("GET", helper, "", token, "", "", 200)
		if json.Unmarshal([]byte(raw), &got) != nil || len(got) != 6 {
			t.Fatal("unexpected host response")
		}
		return got
	}
	initial := read()
	if initial["version"] != "" || initial["reportedAt"] != float64(0) || initial["automatic"] != true || initial["windowUTC"] != "" || initial["pin"] != "" || initial["checkId"] != float64(0) {
		t.Fatal("unexpected policy defaults")
	}
	request("GET", helper, first, "", "", origin, 401)
	request("GET", helper, "", legacy, "", "", 401)
	request("POST", helper, "", legacy, state, "", 401)
	request("POST", updates, first, "", check, origin, 409, owner)
	request("POST", helper, "", token, settings, "", 400)
	request("POST", helper, "", token, state, "", 204)
	request("POST", updates, first, "", settings, origin, 409, owner)
	if read()["reportedAt"] != float64(0) {
		t.Fatal("helper fabricated a report")
	}
	report := func(header string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", reporter, strings.NewReader(sample))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Downbad-Agent", header)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("agent report returned %d want %d", w.Code, status)
		}
	}
	report(`{"version":"v1.4.0","kind":"linux","secret":"fixture"}`, 400)
	report(`{"version":"v1.4.0","kind":"linux"}`, 204)
	report(`{"version":"v1.4.1","kind":"linux"}`, 429)
	latest := read()
	if latest["version"] != "v1.4.0" || latest["reportedAt"] == float64(0) {
		t.Fatal("incorrect latest accepted report")
	}
	request("POST", updates, second, "", settings, origin, 404, other)
	request("POST", updates, first, "", settings, origin, 403, other)
	request("POST", updates, first, "", settings, "https://bad.example", 403, owner)
	request("POST", "/v1/servers/"+machine.ID+"/updates", "", legacy, settings, "", 404)
	request("POST", updates, first, "", strings.Replace(settings, "v1.4.0", "v1.3.2", 1), origin, 409, owner)
	ack := request("POST", updates, first, "", check, origin, 200, owner)
	request("POST", updates, first, "", check, origin, 429, owner)
	request("POST", updates, first, "", settings, origin, 200, owner)
	got := read()
	if got["automatic"] != false || got["pin"] != "v1.4.0" || got["windowUTC"] != "23:59-00:04" || got["checkId"] == float64(0) {
		t.Fatal("policy not preserved")
	}
	var pending struct{ CheckID int64 }
	if json.Unmarshal([]byte(ack), &pending) != nil || float64(pending.CheckID) != got["checkId"] {
		t.Fatal("check id mismatch")
	}
	status := map[string]any{"kind": "linux", "state": "idle", "managed": false, "checkId": pending.CheckID}
	disabled, _ := json.Marshal(status)
	request("POST", helper, "", token, string(disabled), "", 204)
	request("POST", updates, first, "", check, origin, 409, owner)
	request("POST", helper, "", token, state, "", 204)
	if fresh := read(); fresh["checkId"] != got["checkId"] || fresh["reportedAt"] != latest["reportedAt"] || fresh["automatic"] != false {
		t.Fatal("helper changed policy or sample time")
	}
	inventory := request("GET", servers, first, "", "", origin, 200, owner)
	for _, field := range []string{`"updatePolicy"`, `"managed":true`, `"version":"v1.4.0"`, `"state":"current"`} {
		if !strings.Contains(inventory, field) {
			t.Fatalf("missing dashboard %s", field)
		}
	}
	public := request("GET", "/v1/servers", "", legacy, "", "", 200)
	if strings.Contains(public, `"updatePolicy"`) || strings.Contains(public, `"agent"`) {
		t.Fatal("workspace bearer received updater metadata")
	}
	exec("UPDATE overline.servers SET history='[]' WHERE workspace=$1 AND id=$2", owner, machine.ID)
	request("POST", reporter, "", token, sample, "", 204)
	if read()["version"] != "" {
		t.Fatal("legacy report reused previous version")
	}
	request("GET", servers, first, "", "", origin, 200, owner)
	request("DELETE", host, first, "", "", origin, 204, owner)
	request("GET", helper, "", token, "", "", 401)
	request("POST", helper, "", token, state, "", 401)
}
