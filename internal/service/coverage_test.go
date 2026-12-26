package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Exercise public enrollment, signed-in browser approval, claim and the first
// telemetry through the real router. No worker or external check runs here.
func checkCombined(t *testing.T, request assistantRequest, exec func(string, ...any), owner, other, first, second string) {
	t.Helper()
	const origin = "http://localhost:3000"
	const start = "/v1/authorization/start"
	const target = "https://combined.example.com"
	const base = `{"client":"machine","access":"enroll","platform":"linux","name":"combined"`
	const sample = `{"os":"linux","kernel":"fixture","arch":"amd64","cores":2,"uptime":10,"cpu":5,"memory":100,"memoryUsed":20,"disk":100,"diskUsed":60,"tx":0,"rx":0}`
	type view struct {
		ServerID, Stage, MonitorTarget string
		Coverage                       struct {
			State, MonitorID, Error, Status string
			Created                         bool
			CheckedAt                       int64
		}
	}
	for _, invalid := range []string{
		`{"client":"mcp","access":"read","monitorTarget":"https://example.com"}`,
		base + `,"monitorTarget":"https://127.0.0.1/"}`,
		base + `,"monitorTarget":"https://example.com/?token=x"}`,
	} {
		request("POST", start, "", "", invalid, "", 400)
	}
	defer exec("DELETE FROM overline.monitors WHERE workspace=$1 AND target LIKE '%combined.example.com%'", owner)
	defer exec("DELETE FROM overline.servers WHERE workspace=$1 AND name='combined'", owner)
	var original string
	for _, mode := range []string{"create", "reuse", "stale", "quota", "denied", "expired", "service-first", "report-first", "suspended"} {
		machine := base
		if mode != "reuse" {
			machine += `,"monitorTarget":"` + target + `"`
		}
		desktop := strings.HasSuffix(mode, "-first")
		if desktop {
			machine += `,"port":54888,"challenge":"` + strings.Repeat("A", 43) + `"`
		}
		var login struct{ ID, Code, Verifier, MonitorTarget string }
		raw := request("POST", start, "", "", machine+"}", "", 200)
		if json.Unmarshal([]byte(raw), &login) != nil || login.ID == "" || mode != "reuse" && login.MonitorTarget != target {
			t.Fatal("missing start acknowledgement")
		}
		path := "/app/api/developers/requests/" + login.ID
		read := func() view {
			t.Helper()
			var current view
			raw := request("GET", path, first, "", "", origin, 200, owner)
			if json.Unmarshal([]byte(raw), &current) != nil || current.MonitorTarget != target && (mode != "reuse" || current.Stage != "") {
				t.Fatal("missing monitor target")
			}
			return current
		}
		read()
		approve := func(decision, endpoint string, status int) {
			t.Helper()
			request("POST", path, first, "", fmt.Sprintf(`{"decision":%q,"workspace":%q,"code":%q,"monitorTarget":%q}`, decision, owner, login.Code, endpoint), origin, status, owner)
		}
		if mode == "denied" {
			approve("deny", target, 400)
			approve("deny", "", 200)
			request("GET", path, first, "", "", origin, 410, owner)
			exec("DELETE FROM overline.device_requests WHERE id=$1", login.ID)
			continue
		}
		if mode != "reuse" {
			approve("approve", "", 409)
			approve("approve", "https://different.example.com", 409)
		}
		approve("approve", target, 200)
		approve("approve", target, 410)
		request("GET", path, second, "", "", origin, 410, other)
		poll := func(progress string) string {
			return request("POST", "/v1/authorization/poll", "", "", fmt.Sprintf(`{"client":"machine","id":%q,"verifier":%q,"progress":%q}`, login.ID, login.Verifier, progress), "", 200)
		}
		var grant struct{ Install string }
		ticket := poll("")
		if json.Unmarshal([]byte(ticket), &grant) != nil || grant.Install == "" || strings.Contains(ticket, target) {
			t.Fatal("invalid ticket")
		}
		token := request("POST", "/v1/agent/claim", "", grant.Install, "", "", 200)
		before := read()
		if before.Coverage.State != "waiting" || before.Coverage.MonitorID != "" {
			t.Fatal("acted before report")
		}
		add := func(name, endpoint string) string {
			return fmt.Sprintf(`{"expectedName":%q,"monitorTarget":%q,"serverId":%q}`, name, endpoint, before.ServerID)
		}
		payload := add("combined", target)
		request("POST", "/app/api/links", first, "", payload, origin, 409, owner)
		switch mode {
		case "stale":
			exec("UPDATE overline.monitors SET target='https://combined.example.com/new' WHERE workspace=$1 AND id=$2", owner, original)
		case "quota":
			exec("UPDATE overline.workspaces SET monitor_limit=0 WHERE slug=$1", owner)
		case "expired":
			exec("UPDATE overline.device_requests SET expires=0 WHERE id=$1", login.ID)
		case "suspended":
			exec("UPDATE overline.app_users SET suspended=true WHERE id=$1", owner)
		case "service-first":
			poll("running")
		}
		request("POST", "/v1/agent/report", "", token, sample, "", 204)
		if mode == "report-first" {
			if read().Coverage.State != "waiting" {
				t.Fatal("desktop must start before linking")
			}
			poll("running")
		}
		if mode == "suspended" {
			exec("UPDATE overline.app_users SET suspended=false WHERE id=$1", owner)
		}
		if mode == "quota" {
			exec("UPDATE overline.workspaces SET monitor_limit=NULL WHERE slug=$1", owner)
		}
		if mode == "expired" {
			request("GET", path, first, "", "", origin, 410, owner)
		} else {
			v := read()
			if v.Stage != "reported" {
				t.Fatal("expected first report")
			}
			switch mode {
			case "stale", "quota", "suspended":
				if v.Coverage.State != "failed" || v.Coverage.Error == "" || v.Coverage.MonitorID != "" {
					t.Fatalf("expected safe failure for %s", mode)
				}
			default:
				if v.Coverage.State != "linked" || v.Coverage.MonitorID == "" {
					t.Fatalf("unlinked %s", mode)
				}
				if mode == "create" {
					original = v.Coverage.MonitorID
					if !v.Coverage.Created || v.Coverage.CheckedAt != 0 {
						t.Fatal("new monitor needs a real check")
					}
					exec("UPDATE overline.monitors SET checked=200,state='up' WHERE workspace=$1 AND id=$2", owner, original)
					if read().Coverage.CheckedAt != 200 {
						t.Fatal("missing observation")
					}
					// Simulate a later edit and explicit re-link using the same IDs.
					exec("UPDATE overline.monitors SET target='https://changed.example.com/' WHERE workspace=$1 AND id=$2", owner, original)
					if stale := read().Coverage; stale.State != "failed" || stale.CheckedAt != 0 || stale.Status != "" {
						t.Fatal("different target leaked into progress")
					}
					exec("UPDATE overline.monitors SET target='https://combined.example.com/' WHERE workspace=$1 AND id=$2", owner, original)
					request("POST", "/app/api/links", first, "", payload, origin, 403)
					request("POST", "/app/api/links", first, "", payload, origin, 403, other)
					request("POST", "/app/api/links", second, "", payload, origin, 404, other)
					request("POST", "/app/api/links", first, "", add("wrong", target), origin, 409, owner)
					request("POST", "/app/api/links", first, "", add("combined", "combined.example.com:443"), origin, 200, owner)
					for _, field := range []string{"paused", "published"} {
						exec("UPDATE overline.monitors SET "+field+"=true WHERE workspace=$1 AND id=$2", owner, original)
						request("POST", "/app/api/links", first, "", payload, origin, 409, owner)
						exec("UPDATE overline.monitors SET "+field+"=false WHERE workspace=$1 AND id=$2", owner, original)
					}
				} else if mode == "reuse" && (v.Coverage.Created || v.Coverage.MonitorID != original) {
					t.Fatal("did not reuse")
				}
				result := request("POST", "/app/api/links", first, "", payload, origin, 200, owner)
				if !strings.Contains(result, v.Coverage.MonitorID) || !strings.Contains(result, `"created":false`) {
					t.Fatal("retry duplicated a monitor")
				}
			}
		}
		if mode == "expired" || mode == "quota" || mode == "stale" || mode == "suspended" {
			if strings.Contains(request("GET", "/app/api/links", first, "", "", origin, 200, owner), before.ServerID) {
				t.Fatal("unexpected link")
			}
		}
		exec("DELETE FROM overline.device_requests WHERE id=$1", login.ID)
		exec("DELETE FROM overline.servers WHERE workspace=$1 AND id=$2", owner, before.ServerID)
	}
}
