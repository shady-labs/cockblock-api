package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Exercise the full router as two signed-in users and a scoped admin visit.
// The first monitor has the same ID in both workspaces.
func checkDashboardLinks(t *testing.T, request assistantRequest, exec func(string, ...any), owner, other, first, second, legacy, key, monitor, visit string) {
	t.Helper()
	const origin = "http://localhost:3000"
	const path = "/app/api/links"
	const monitorSeed = "INSERT INTO overline.monitors(workspace,id,name,kind,target,period,timeout,slow,threshold,published,created,due) VALUES($1,$2,'API','http','https://example.invalid/',120,8,500,2,false,0,123456)"
	const serverSeed = "INSERT INTO overline.servers(workspace,id,name,token_hash,created) VALUES($1,$2,'Linked',$3,1)"
	local, another, foreign, extra := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(monitorSeed, owner, extra)
	exec(serverSeed, owner, local, uuid.NewString())
	exec(serverSeed, owner, another, uuid.NewString())
	exec(serverSeed, other, foreign, uuid.NewString())
	defer exec("DELETE FROM overline.servers WHERE workspace IN ($1,$2) AND id IN ($3,$4,$5)", owner, other, local, another, foreign)
	defer exec("DELETE FROM overline.monitors WHERE workspace=$1 AND id=$2", owner, extra)
	withTarget := func(m, s, target string) string {
		return fmt.Sprintf(`{"monitorId":%q,"serverId":%q,"linked":true,"target":%q}`, m, s, target)
	}
	payload := func(m, s string, linked bool) string {
		if linked {
			if m == extra {
				return withTarget(m, s, "https://example.invalid/")
			}
			return withTarget(m, s, "https://example.invalid")
		}
		return fmt.Sprintf(`{"monitorId":%q,"serverId":%q,"linked":%t}`, m, s, linked)
	}
	list := func(session, slug string, want int) string {
		t.Helper()
		raw := request("GET", path, session, "", "", origin, 200, slug)
		var got struct{ Items []map[string]string }
		if json.Unmarshal([]byte(raw), &got) != nil || got.Items == nil || len(got.Items) != want {
			t.Fatalf("unexpected link inventory: %d, want %d", len(got.Items), want)
		}
		for _, pair := range got.Items {
			if len(pair) != 2 || pair["serverId"] == "" || pair["monitorId"] == "" {
				t.Fatal("link response must contain only IDs")
			}
		}
		return raw
	}
	link := payload(monitor, local, true)
	list(first, owner, 0)
	request("GET", path, "", legacy, "", "", 401)
	request("GET", path, first, key, "", origin, 403, owner)
	request("GET", "/v1/links", "", legacy, "", "", 404)
	request("GET", "/v1/links", "", key, "", "", 403)
	request("POST", "/v1/links", "", legacy, link, "", 404)
	request("POST", "/v1/links", "", key, link, "", 403)
	request("POST", path, "", "", link, origin, 401)
	request("POST", path, first, "", link, origin, 403)
	request("POST", path, first, "", link, "https://bad.example", 403, owner)
	request("POST", path, first, "", link, origin, 403, other)
	request("POST", path, first, "", link, origin, 403, owner, owner)
	request("POST", path, second, "", link, origin, 404, other)
	request("POST", path, first, "", payload(monitor, foreign, true), origin, 404, owner)
	request("POST", path, second, "", payload(extra, foreign, true), origin, 404, other)
	for _, raw := range []string{
		"{}", payload("", local, true),
		strings.Replace(link, "true", "null", 1),
		strings.Replace(link, "true", `"true"`, 1),
		link[:len(link)-1] + `,"extra":"x"}`,
		strings.Replace(payload(monitor, local, false), "false", "true", 1),
		strings.Replace(link, "true", "false", 1),
		strings.Replace(link, `"https://example.invalid"`, "null", 1),
	} {
		request("POST", path, first, "", raw, origin, 400, owner)
	}
	list(first, owner, 0)
	for range 2 {
		request("POST", path, first, "", link, origin, 204, owner)
	}
	request("POST", path, first, "", payload(monitor, another, true), origin, 204, owner)
	request("POST", path, first, "", payload(extra, local, true), origin, 204, owner)
	list(first, owner, 3)
	list(second, other, 0)
	adminPath := "/admin/workspace/" + visit + "/api/links"
	request("POST", adminPath, first, "", link, origin, 404)
	request("POST", adminPath, first, "", payload(monitor, foreign, true), origin, 204)
	if !strings.Contains(list(second, other, 1), foreign) || strings.Contains(list(first, owner, 3), foreign) {
		t.Fatal("visit escaped workspace")
	}
	for range 2 {
		request("POST", path, first, "", payload(monitor, local, false), origin, 204, owner)
	}
	list(first, owner, 2)
	for _, raw := range []string{
		request("GET", "/v1/monitors", "", legacy, "", "", 200),
		request("GET", "/v1/monitors", "", key, "", "", 200),
	} {
		if strings.Contains(raw, local) || strings.Contains(raw, another) {
			t.Fatal("server ID leaked to monitor reads")
		}
	}
	target := "/app/api/monitors/" + extra
	request("PATCH", target, first, "", `{"name":"Renamed"}`, origin, 200, owner)
	request("PATCH", target, first, "", `{"target":"https://other.invalid/"}`, origin, 409, owner)
	list(first, owner, 2)
	request("PATCH", target, first, "", `{"target":"https://other.invalid/","expectedTarget":"https://example.invalid/","replaceTarget":true}`, origin, 200, owner)
	if strings.Contains(list(first, owner, 1), extra) {
		t.Fatal("target replacement retained a stale link")
	}
	stale := request("POST", path, first, "", payload(extra, local, true), origin, 409, owner)
	if strings.Contains(stale, ".invalid") {
		t.Fatal("replacement conflict leaked a target")
	}
	list(first, owner, 1)
	request("POST", path, first, "", withTarget(extra, local, "https://other.invalid/"), origin, 204, owner)
	request("DELETE", target, first, "", "", origin, 204, owner)
	list(first, owner, 1)
	request("DELETE", "/app/api/servers/"+another, first, "", "", origin, 204, owner)
	list(first, owner, 0)
	list(second, other, 1)
	request("POST", path, first, "", payload(monitor, another, false), origin, 404, owner)
	// Heartbeat monitors have no target and never send a heartbeat secret.
	exec("INSERT INTO overline.monitors(workspace,id,name,kind,period,timeout,slow,threshold,published,created,due) VALUES($1,$2,'Task','heartbeat',120,8,500,2,false,0,123456)", owner, extra)
	request("POST", path, first, "", withTarget(extra, local, ""), origin, 204, owner)
	list(first, owner, 1)
}
