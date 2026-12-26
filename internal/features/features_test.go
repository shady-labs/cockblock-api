package features

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func TestBody(t *testing.T) {
	for _, tc := range []struct {
		body, typ string
		status    int
	}{
		{"{}", "application/json; charset=utf-8", 0},
		{"{}", "", 415},
		{"[]", "application/json", 400},
		{"null", "application/json", 400},
		{"{}{}", "application/json", 400},
		{strings.Repeat(" ", 32767) + "{}", "application/json", 413},
	} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.typ)
		r.ContentLength = -1
		_, err := Body(r)
		if tc.status == 0 && err != nil || tc.status != 0 && (err == nil || err.Status != tc.status) {
			t.Fatalf("status %d: %v", tc.status, err)
		}
	}
	if val, e := Text("\ufeff🟨  ", "color", 2, false); e != nil || val != "🟨" {
		t.Fatalf("unexpected text %q / %v", val, e)
	}
	if _, e := Text("🟨", "color", 1, false); e == nil {
		t.Fatal("expected two UTF-16 code units")
	}
}

func TestMonitorValidation(t *testing.T) {
	t.Setenv("OVERLINE_TICK_SECRET", "test")
	for _, tc := range []struct {
		payload string
		pilot   bool
		want    string
	}{
		{`{"type":"heartbeat","name":"Job","intervalSeconds":15}`, false, "intervalSeconds must be an integer between 30 and 86400."},
		{`{"type":"heartbeat","name":"Job","intervalSeconds":60}`, true, "intervalSeconds must be an integer between 120 and 86400."},
		{`{"type":"heartbeat","name":"Job","slowMs":false}`, false, "slowMs must be an integer between 0 and 45000."},
		{`{"type":"heartbeat","target":"test"}`, true, "A heartbeat monitor receives a generated URL."},
		{`{"type":"http","target":"http://127.0.0.1"}`, false, "The destination must use a public IP address."},
		{`{"type":"tcp","target":"db"}`, false, "Use a host:port or [IPv6]:port TCP address."},
		{`{"type":"http","name":"App","target":"https://example.org","published":1}`, false, "published must be a boolean."},
	} {
		q := request{}
		if err := json.Unmarshal([]byte(tc.payload), &q.values); err != nil {
			t.Fatal(err)
		}
		_, err := q.monitorSettings(nil, tc.pilot)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v", tc.payload, err)
		}
	}
}

func connect(t *testing.T) *pgxpool.Pool {
	t.Helper()
	connection := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("requires local disposable PostgreSQL")
	}
	loc, err := url.Parse(connection)
	if err != nil || (loc.Hostname() != "localhost" && loc.Hostname() != "127.0.0.1" && loc.Hostname() != "::1") || !strings.HasPrefix(loc.Path, "/cockblock_go_test") {
		t.Fatal("expected a loopback test database")
	}
	store, err := postgres.Open(t.Context(), connection, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store.Pool()
}

func tenant(t *testing.T, pool *pgxpool.Pool, pilot bool) string {
	t.Helper()
	slug := "go-features-" + uuid()[:16]
	_, err := pool.Exec(t.Context(), "INSERT INTO overline.workspaces(slug,name,token_hash,created,self_serve) VALUES ($1,$1,$1,0,$2)", slug, pilot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, sql := range []string{
			"DELETE FROM overline.subscriptions WHERE workspace=$1",
			"DELETE FROM overline.incidents WHERE workspace=$1",
			"DELETE FROM overline.monitors WHERE workspace=$1",
			"DELETE FROM overline.workspaces WHERE slug=$1",
		} {
			if _, err := pool.Exec(ctx, sql, slug); err != nil {
				t.Error(err)
			}
		}
	})
	return slug
}

func invoke(ctx context.Context, pool *pgxpool.Pool, slug, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, method, "/v1"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	Serve(rec, r, pool, slug)
	return rec
}

func TestWorkspaceFeatures(t *testing.T) {
	pool := connect(t)
	a, b := tenant(t, pool, false), tenant(t, pool, true)
	call := func(slug, method, path, payload string, status int) object {
		t.Helper()
		w := invoke(t.Context(), pool, slug, method, path, payload)
		if w.Code != status {
			t.Fatalf("%s %s expected %d, got %d", method, path, status, w.Code)
		}
		if w.Code == 204 {
			if w.Body.Len() != 0 {
				t.Fatal("unexpected 204 body")
			}
			return nil
		}
		var value object
		if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	monitor := call(a, "POST", "/monitors", `{"type":"http","name":"API","target":"https://example.org","published":true}`, 201)
	id := monitor["id"].(string)
	if monitor["target"] != "https://example.org/" || monitor["status"] != "pending" {
		t.Fatal("new monitor defaults")
	}
	path := "/monitors/" + id
	call(a, "GET", path, "", 200)
	call(b, "GET", path, "", 404)
	call(b, "DELETE", path, "", 404)
	call(a, "POST", path+"/check", "", 202)
	updated := call(a, "PATCH", path, `{"paused":true}`, 200)
	if updated["status"] != "paused" || updated["published"] != true {
		t.Fatal("sparse patch")
	}
	call(a, "POST", path+"/check", "", 409)
	call(a, "PATCH", path, `{"type":"tcp"}`, 400)
	call(a, "PATCH", path, `{"paused":false}`, 200)
	if _, err := pool.Exec(t.Context(), `UPDATE overline.monitors SET checked=$3, lease='leased', lease_until=$3, state='down' WHERE workspace=$1 AND id=$2`, a, id, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	call(a, "POST", path+"/check", "", 429)
	heartbeat := call(b, "POST", "/monitors", `{"type":"heartbeat","name":"Heartbeat"}`, 201)
	if !regexp.MustCompile(`^/heartbeat/[A-Za-z0-9_-]{43}$`).MatchString(heartbeat["heartbeatPath"].(string)) || heartbeat["intervalSeconds"] != float64(120) {
		t.Fatal("heartbeat setup")
	}
	if call(b, "GET", "/monitors/"+heartbeat["id"].(string), "", 200)["heartbeatPath"] != nil {
		t.Fatal("exposed heartbeat capability")
	}
	call(b, "POST", "/monitors", `{"type":"tcp","name":"TCP","target":"db.example.org:5432"}`, 201)

	page := call(a, "PATCH", "/status-page", `{"title":"Public","theme":"graphite","description":"Status","enabled":true}`, 200)
	if page["path"] != "/status/"+a || page["theme"] != "graphite" {
		t.Fatal("page settings")
	}
	call(a, "PATCH", "/status-page", `{"theme":null}`, 400)
	if call(a, "GET", "/status-page", "", 200)["theme"] != "graphite" {
		t.Fatal("invalid patch committed")
	}
	component := call(a, "POST", "/status-page/components", `{"name":"Dashboard"}`, 201)["id"].(string)
	componentPath := "/status-page/components/" + component
	call(a, "PATCH", componentPath, `{"state":"degraded"}`, 200)
	call(b, "DELETE", componentPath, "", 404)
	components := call(a, "GET", "/status-page/components", "", 200)
	if len(components["items"].([]any)) != 1 || len(components["monitors"].([]any)) != 1 {
		t.Fatal("public component and monitor projection")
	}
	post := fmt.Sprintf(`{"title":"Portal","componentId":"%s","impact":"minor","published":true,"state":"investigating","message":"Looking into it"}`, component)
	call(b, "POST", "/incidents", post, 400)
	if len(call(b, "GET", "/incidents", "", 200)["items"].([]any)) != 0 {
		t.Fatal("failed cross-workspace insert persisted")
	}
	incident := call(a, "POST", "/incidents", post, 201)["id"].(string)
	updatePath := "/incidents/" + incident + "/updates"
	update := `{"state":"resolved","message":"Recovered"}`
	call(b, "POST", updatePath, update, 404)
	call(a, "POST", updatePath, update, 204)
	published := call(a, "GET", "/incidents?published=true", "", 200)["items"].([]any)[0].(object)
	if published["resolved"] == nil || published["component"] != component || len(published["updates"].([]any)) != 2 {
		t.Fatal("incident details")
	}
	call(a, "DELETE", componentPath, "", 204)
	if call(a, "GET", "/incidents", "", 200)["items"].([]any)[0].(object)["component"] != nil {
		t.Fatal("deleted component reference retained")
	}

	hook := fmt.Sprintf(`{"name":"Inbox","url":"https://example.org/hook","monitorId":"%s"}`, id)
	call(b, "POST", "/webhooks", hook, 400)
	subscription := call(a, "POST", "/webhooks", hook, 201)
	if _, ok := subscription["url"]; ok {
		t.Fatal("exposed webhook URL")
	}
	hookPath := "/webhooks/" + subscription["id"].(string)
	call(b, "POST", hookPath+"/test", "", 404)
	delivery := call(a, "POST", hookPath+"/test", "", 202)["deliveryId"]
	call(a, "POST", hookPath+"/test", "", 429)
	deliveries := call(a, "GET", "/deliveries", "", 200)["items"].([]any)
	if len(deliveries) != 1 || deliveries[0].(object)["id"] != delivery {
		t.Fatal("test delivery failed")
	}
	call(a, "PATCH", hookPath, `{"enabled":false}`, 200)
	call(a, "DELETE", hookPath, "", 204)

	if _, err := pool.Exec(t.Context(), `INSERT INTO overline.checks(workspace,monitor,time,state,detail) VALUES($1,$2,1,'down','check')`, a, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO overline.incidents(workspace,id,monitor,title,impact,state,published,automatic,opened) VALUES($1,'auto',$2,'Outage','major','investigating',true,true,1)`, a, id); err != nil {
		t.Fatal(err)
	}
	replace := `{"target":"https://example.org/new","expectedTarget":"https://example.org/","replaceTarget":true}`
	call(a, "PATCH", path, `{"target":"https://example.org/new"}`, 409)
	call(a, "PATCH", path, replace, 409)
	var open bool
	if err := pool.QueryRow(t.Context(), "SELECT resolved IS NULL FROM overline.incidents WHERE workspace=$1 AND id='auto'", a).Scan(&open); err != nil || !open {
		t.Fatal("target edit closed an incident")
	}
	if _, err := pool.Exec(t.Context(), "UPDATE overline.incidents SET resolved=2,state='resolved' WHERE workspace=$1 AND id='auto'", a); err != nil {
		t.Fatal(err)
	}
	call(a, "PATCH", path, strings.Replace(replace, "example.org/", "stale.org/", -1), 409)
	if len(call(a, "GET", path+"/checks", "", 200)["items"].([]any)) == 0 {
		t.Fatal("lost history before consent")
	}
	changed := call(a, "PATCH", path, replace, 200)
	if changed["status"] != "pending" || changed["checkedAt"] != nil {
		t.Fatal("target change did not reset old results")
	}
	if len(call(a, "GET", path+"/checks", "", 200)["items"].([]any)) != 0 {
		t.Fatal("retained stale checks")
	}
	var resolved bool
	if err := pool.QueryRow(t.Context(), "SELECT resolved IS NOT NULL FROM overline.incidents WHERE workspace=$1 AND id='auto'", a).Scan(&resolved); err != nil || !resolved {
		t.Fatal("target change did not resolve automatic incident")
	}
	call(a, "DELETE", path, "", 204)
}

func TestConcurrentQuota(t *testing.T) {
	pool := connect(t)
	slug := tenant(t, pool, true)
	codes := make(chan int, 8)
	for range cap(codes) {
		go func() {
			codes <- invoke(t.Context(), pool, slug, "POST", "/monitors", `{"name":"Job","type":"heartbeat"}`).Code
		}()
	}
	counts := map[int]int{}
	for range cap(codes) {
		counts[<-codes]++
	}
	if counts[201] != 3 || counts[409] != 5 {
		t.Fatalf("concurrent creates: %v", counts)
	}
}

// PostgreSQL rejects NUL in text. Force failure in the update insert after
// writing the incident row so this test observes a real transaction rollback.
func TestIncidentRollback(t *testing.T) {
	pool := connect(t)
	slug := tenant(t, pool, false)
	body := `{"state":"investigating","message":"invalid\u0000message","title":"Rollback","impact":"minor"}`
	if got := invoke(t.Context(), pool, slug, "POST", "/incidents", body).Code; got != 500 {
		t.Fatalf("expected database rejection, got %d", got)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM overline.incidents WHERE workspace=$1", slug).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failed insert left %d incidents: %v", n, err)
	}
	w := invoke(t.Context(), pool, slug, "POST", "/incidents", strings.Replace(body, "\\u0000", " ", 1))
	if w.Code != 201 {
		t.Fatalf("valid insert failed with %d", w.Code)
	}
	var data object
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	path := "/incidents/" + data["id"].(string) + "/updates"
	if got := invoke(t.Context(), pool, slug, "POST", path, strings.Replace(body, "investigating", "resolved", 1)).Code; got != 500 {
		t.Fatalf("expected database rejection, got %d", got)
	}
	var unchanged bool
	if err := pool.QueryRow(t.Context(), `SELECT state='investigating' AND resolved IS NULL FROM overline.incidents WHERE workspace=$1`, slug).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("failed update persisted state: %v", err)
	}
}

func TestRegionalSettings(t *testing.T) {
	pool := connect(t)
	a, b := tenant(t, pool, true), tenant(t, pool, true)
	call := func(slug, method, path, payload string, want int) object {
		t.Helper()
		rec := invoke(t.Context(), pool, slug, method, path, payload)
		if rec.Code != want {
			t.Fatalf("wanted %d got %d", want, rec.Code)
		}
		var v object
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	const payload = `{"type":"http","target":"https://example.org","name":"web","region":"bom1"}`
	t.Setenv("OVERLINE_PROBE_BOM1_HOST", "fixture.vercel.app")
	t.Setenv("OVERLINE_PROBE_BOM1_KEY", strings.Repeat("a", 32))
	t.Setenv("OVERLINE_PROBE_BOM1_VERIFIED", "")
	call(a, "POST", "/monitors", payload, 400)
	t.Setenv("OVERLINE_PROBE_BOM1_VERIFIED", "fixture.vercel.app")
	call(a, "POST", "/monitors", `{"type":"tcp","name":"test","target":"example.org:80","region":"bom1"}`, 400)
	call(a, "POST", "/monitors", strings.Replace(payload, "bom1", "other", 1), 400)
	v := call(a, "POST", "/monitors", payload, 201)
	if v["region"] != "bom1" || v["intervalSeconds"] != float64(300) {
		t.Fatal("wrong region defaults")
	}
	path := "/monitors/" + v["id"].(string)
	call(b, "POST", "/monitors", payload, 409)
	call(b, "PATCH", path, `{"region":"iad1"}`, 404)
	call(a, "POST", path+"/check", "", 429)
	call(a, "PATCH", path, `{"intervalSeconds":120}`, 400)
	call(a, "PATCH", path, `{"timeoutSeconds":9}`, 400)
	if call(a, "PATCH", path, `{"name":"new"}`, 200)["region"] != "bom1" {
		t.Fatal("lost selection")
	}
	call(a, "PATCH", path, `{"region":"iad1","intervalSeconds":120}`, 200)
	call(b, "POST", "/monitors", payload, 201)
}
