package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type assistantRequest func(method, path, session, key, body, from string, status int, expected ...string) string

func checkAssistant(t *testing.T, request assistantRequest, exec func(string, ...any), owner, other, first, second, monitor string) {
	t.Helper()
	const origin = "http://localhost:3000"
	const start = "/v1/authorization/start"
	const poll = "/v1/authorization/poll"
	const base = "/app/api/developers"
	const activity = base + "/activity"
	type login struct{ ID, Verifier, Code string }
	startLogin := func(kind, access string) login {
		t.Helper()
		var d login
		raw := request("POST", start, "", "", fmt.Sprintf(`{"client":%q,"access":%q}`, kind, access), "", 200)
		if json.Unmarshal([]byte(raw), &d) != nil || len(d.Verifier) != 43 || len(d.Code) != 8 || uuid.Validate(d.ID) != nil {
			t.Fatal("bad device request")
		}
		return d
	}
	exchange := func(d login, kind string, status int) string {
		t.Helper()
		return request("POST", poll, "", "", fmt.Sprintf(`{"client":%q,"id":%q,"verifier":%q}`, kind, d.ID, d.Verifier), "", status)
	}
	decide := func(d login, slug, decision, code string, status int) {
		t.Helper()
		request("POST", base+"/requests/"+d.ID, first, "", fmt.Sprintf(`{"decision":%q,"workspace":%q,"code":%q}`, decision, slug, code), origin, status)
	}
	request("POST", start, "", "", `{"client":"mcp","access":"write"}`, "", 400)
	// Machine approval never yields a developer credential.
	request("POST", start, "", "", `{"client":"machine","access":"enroll","platform":"other","name":"pc"}`, "", 400)
	for _, platform := range []string{"linux", "windows", "darwin"} {
		begin := func() login {
			var d login
			if json.Unmarshal([]byte(request("POST", start, "", "", fmt.Sprintf(`{"client":"machine","access":"enroll","platform":%q,"name":"test-%s"}`, platform, platform), "", 200)), &d) != nil {
				t.Fatal("start")
			}
			return d
		}
		blocked := begin()
		decide(blocked, owner, "approve", blocked.Code, 200)
		exec("UPDATE overline.workspaces SET agent_signup=false WHERE slug=$1", owner)
		exchange(blocked, "machine", 403)
		exec("UPDATE overline.workspaces SET agent_signup=true,server_limit=0 WHERE slug=$1", owner)
		exchange(blocked, "machine", 409)
		exec("UPDATE overline.workspaces SET server_limit=20 WHERE slug=$1", owner)
		exec("DELETE FROM overline.device_requests WHERE id=$1", blocked.ID)
		d := begin()
		details := request("GET", base+"/requests/"+d.ID, first, "", "", origin, 200)
		if !strings.Contains(details, "test-"+platform) || strings.Contains(details, "grantMinutes") {
			t.Fatal("machine preview")
		}
		exchange(d, "cli", 404)
		if !strings.Contains(exchange(d, "machine", 200), "pending") {
			t.Fatal("approval required")
		}
		decide(d, other, "approve", d.Code, 403)
		decide(d, owner, "approve", "bad", 400)
		decide(d, owner, "approve", d.Code, 200)
		decide(d, owner, "approve", d.Code, 410)
		var ticket struct{ Install, Token string }
		if json.Unmarshal([]byte(exchange(d, "machine", 200)), &ticket) != nil || !strings.HasPrefix(ticket.Install, "ovi_") || ticket.Token != "" {
			t.Fatal("expected only an install ticket")
		}
		waiting := exchange(d, "machine", 200)
		if !strings.Contains(waiting, "waiting") || strings.Contains(waiting, "ovi_") {
			t.Fatal("ticket replay")
		}
		token := request("POST", "/v1/agent/claim", "", ticket.Install, "", "", 200)
		request("POST", "/v1/agent/claim", "", ticket.Install, "", "", 401)
		if !strings.Contains(exchange(d, "machine", 200), "waiting") {
			t.Fatal("claim alone is not verification")
		}
		request("POST", "/v1/agent/report", "", token, fmt.Sprintf(`{"os":%q,"kernel":"fixture","arch":"amd64","cores":2,"uptime":10,"cpu":5,"memory":100,"memoryUsed":20,"disk":100,"diskUsed":60,"tx":0,"rx":0}`, platform), "", 204)
		if !strings.Contains(exchange(d, "machine", 200), "reported") {
			t.Fatal("report not verified")
		}
		// A reported installation resolves to one server in the approving
		// workspace. A web monitor or link is never created as a side effect.
		var progress struct{ ServerID, Stage, Workspace string }
		if json.Unmarshal([]byte(request("GET", base+"/requests/"+d.ID, first, "", "", origin, 200, owner)), &progress) != nil || progress.Stage != "reported" || progress.Workspace != owner || progress.ServerID == "" {
			t.Fatal("missing reported server identity")
		}
		var hosts struct {
			Items []struct {
				ID, Name, EnrollmentState string
				History                   []json.RawMessage
			}
		}
		if json.Unmarshal([]byte(request("GET", "/app/api/servers", first, "", "", origin, 200, owner)), &hosts) != nil {
			t.Fatal("invalid host inventory")
		}
		found := 0
		for _, host := range hosts.Items {
			if host.ID == progress.ServerID && host.Name == "test-"+platform && host.EnrollmentState == "active" && len(host.History) == 1 {
				found++
			}
		}
		if found != 1 || strings.Contains(request("GET", "/app/api/monitors", first, "", "", origin, 200, owner), "test-"+platform) || strings.Contains(request("GET", "/app/api/links", first, "", "", origin, 200, owner), progress.ServerID) {
			t.Fatal("machine enrollment missing in Infrastructure or created an unexpected monitor association")
		}
		dup := begin()
		decide(dup, owner, "approve", dup.Code, 200)
		exchange(dup, "machine", 409)
		exec("DELETE FROM overline.device_requests WHERE id=$1 OR id=$2", d.ID, dup.ID)
		exec("DELETE FROM overline.servers WHERE workspace=$1 AND name=$2", owner, "test-"+platform)
	}
	checkDesktop(t, request, exec, owner, other, first, second)
	checkCombined(t, request, exec, owner, other, first, second)
	expired := startLogin("cli", "read")
	exec("UPDATE overline.device_requests SET expires=0 WHERE id=$1", expired.ID)
	decide(expired, owner, "approve", expired.Code, 410)
	exchange(expired, "cli", 404)
	locked := startLogin("cli", "read")
	for range 5 {
		decide(locked, owner, "approve", "bad", 400)
	}
	decide(locked, owner, "approve", locked.Code, 410)
	if !strings.Contains(exchange(locked, "cli", 200), `"state":"deny"`) {
		t.Fatal("code retry cap failed")
	}
	denied := startLogin("mcp", "read")
	decide(denied, owner, "deny", "", 200)
	if !strings.Contains(exchange(denied, "mcp", 200), `"state":"deny"`) {
		t.Fatal("not denied")
	}
	issue := func(kind, access string) string {
		t.Helper()
		d := startLogin(kind, access)
		details := request("GET", base+"/requests/"+d.ID, first, "", "", origin, 200)
		if strings.Contains(details, d.Verifier) || strings.Contains(details, d.Code) || access == "read" && strings.Contains(details, ":write") {
			t.Fatal("unsafe preview")
		}
		exchange(d, "other", 404)
		invalid := d
		invalid.Verifier = strings.Repeat("x", 43)
		exchange(invalid, kind, 404)
		if !strings.Contains(exchange(d, kind, 200), "pending") {
			t.Fatal("missing pending state")
		}
		decide(d, owner, "approve", "bad", 400)
		decide(d, other, "approve", d.Code, 403)
		decide(d, owner, "approve", d.Code, 200)
		decide(d, owner, "approve", d.Code, 410)
		var grant struct{ Token, Workspace string }
		if json.Unmarshal([]byte(exchange(d, kind, 200)), &grant) != nil || grant.Workspace != owner || !strings.HasPrefix(grant.Token, "dba_") {
			t.Fatal("grant missing")
		}
		exchange(d, kind, 404)
		return grant.Token
	}
	cli := issue("cli", "read")
	request("GET", "/v1/monitors", "", cli, "", "", 200, owner)
	request("GET", "/v1/monitors", "", cli, "", "", 403, other)
	request("POST", "/v1/monitors", "", cli, "{}", "", 403)
	request("POST", "/mcp", "", cli, "{}", "", 403)
	write := issue("cli", "write")
	request("POST", "/v1/monitors", "", write, "{}", "", 400)
	request("POST", "/v1/incidents", "", write, "{}", "", 403)
	read := issue("mcp", "read")
	request("GET", "/v1/monitors", "", read, "", "", 403)
	tool := func(token, name, args string) string {
		t.Helper()
		return request("POST", "/mcp", "", token, fmt.Sprintf(`{"jsonrpc":"2.0","id":"private-id","method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, args), "", 200)
	}
	tool(read, "list_monitors", "{}")
	tool(read, "private-name", `{"secret":"private-data"}`)
	tool(read, "get_incident", `{"id":"private-resource"}`)
	if !strings.Contains(tool(read, "propose_change", "{}"), "missing scope") {
		t.Fatal("unexpected proposals")
	}
	mcp := issue("mcp", "propose")
	t.Setenv("DOWNBAD_MCP_APPROVALS", "")
	type plan struct{ ID, Digest, Before, After, State string }
	propose := func(action, target, value string) plan {
		t.Helper()
		result := tool(mcp, "propose_change", fmt.Sprintf(`{"action":%q,"target":%q,"value":%q}`, action, target, value))
		var response struct {
			Result struct{ Content []struct{ Text string } }
		}
		var p plan
		if json.Unmarshal([]byte(result), &response) != nil || len(response.Result.Content) != 1 || json.Unmarshal([]byte(response.Result.Content[0].Text), &p) != nil || p.State != "pending" || len(p.Digest) != 64 || p.After != value || p.Before == value {
			t.Fatal("bad proposal")
		}
		return p
	}
	review := func(p plan, decision string, status int) {
		t.Helper()
		request("POST", base+"/plans/"+p.ID, first, "", fmt.Sprintf(`{"decision":%q,"workspace":%q,"digest":%q}`, decision, owner, p.Digest), origin, status)
	}
	p := propose("status.theme", "status-page", "graphite")
	if p != propose("status.theme", "status-page", "graphite") {
		t.Fatal("unstable retry")
	}
	review(p, "approve", 409)
	t.Setenv("DOWNBAD_MCP_APPROVALS", "1")
	wrong := p
	wrong.Digest = "wrong"
	review(wrong, "approve", 409)
	request("POST", base+"/plans/"+p.ID, second, "", fmt.Sprintf(`{"decision":"approve","workspace":%q,"digest":%q}`, other, p.Digest), origin, 404)
	review(p, "cancel", 200)
	review(p, "approve", 409)
	p = propose("status.theme", "status-page", "graphite")
	exec("UPDATE overline.workspaces SET page_title='changed' WHERE slug=$1", owner)
	review(p, "approve", 409)
	p = propose("status.theme", "status-page", "graphite")
	exec("UPDATE overline.assistant_plans SET expires=0 WHERE workspace=$1 AND id=$2", owner, p.ID)
	review(p, "approve", 409)
	p = propose("status.theme", "status-page", "graphite")
	review(p, "approve", 200)
	exec("UPDATE overline.workspaces SET page_theme='light' WHERE slug=$1", owner)
	review(p, "approve", 200)
	if !strings.Contains(request("GET", "/v1/status-page", "", cli, "", "", 200), `"theme":"light"`) {
		t.Fatal("replayed write")
	}
	p = propose("monitor.slowMs", monitor, "700")
	review(p, "approve", 200)
	if !strings.Contains(request("GET", "/v1/monitors", "", cli, "", "", 200), `"slowMs":700`) {
		t.Fatal("monitor write missing")
	}
	hook := uuid.NewString()
	exec("INSERT INTO overline.subscriptions(workspace,id,name,url,event,created) VALUES($1,$2,'test','https://example.invalid/private-destination','both',0)", owner, hook)
	defer exec("DELETE FROM overline.subscriptions WHERE workspace=$1 AND id=$2", owner, hook)
	p = propose("alert.enabled", hook, "false")
	review(p, "approve", 200)
	if !strings.Contains(request("GET", "/v1/webhooks", "", cli, "", "", 200), `"enabled":false`) {
		t.Fatal("alert write missing")
	}
	p = propose("status.theme", "status-page", "graphite")
	exec("UPDATE overline.developer_keys SET revoked=1 WHERE workspace=$1 AND client='mcp'", owner)
	request("POST", "/mcp", "", mcp, "{}", "", 401)
	review(p, "approve", 409)
	for i := 0; i < 26; i++ {
		request("POST", "/mcp", "", cli, "{}", "", 403)
	}
	seen := map[string]bool{}
	all := ""
	cursor := ""
	for {
		raw := request("GET", activity+"?cursor="+cursor, first, "", "", origin, 200)
		all += raw
		var a struct {
			Events     []struct{ ID string }
			NextCursor string
		}
		if json.Unmarshal([]byte(raw), &a) != nil || len(a.Events) > 25 {
			t.Fatal("invalid audit page")
		}
		for _, e := range a.Events {
			if seen[e.ID] || uuid.Validate(e.ID) != nil {
				t.Fatal("invalid correlation ID")
			}
			seen[e.ID] = true
		}
		cursor = a.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) < 30 || strings.Contains(all, "private-") || strings.Contains(all, mcp) || strings.Contains(all, "example.invalid") {
		t.Fatal("unsafe or incomplete audit")
	}
	for _, s := range []string{"success", "failure", "denied", "applied", "cancelled", "stale", "replay", "expired", "revoked", "mismatch", "disabled"} {
		if !strings.Contains(all, s) {
			t.Errorf("missing audit evidence %s", s)
		}
	}
	if strings.Contains(request("GET", activity, second, "", "", origin, 200), owner) {
		t.Fatal("leaked activity")
	}
	exec("UPDATE overline.assistant_events SET created=0 WHERE workspace=$1", owner)
	if !strings.Contains(request("GET", activity, first, "", "", origin, 200), `"events":[]`) {
		t.Fatal("old events still visible")
	}
}
