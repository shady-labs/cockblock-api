package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/emaildelivery"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func checkEmailAlerts(t *testing.T, req assistantRequest, exec func(string, ...any), owner, other, first, second, legacy, key, monitor, visit, foreign string, pool *pgxpool.Pool) {
	const origin = "http://localhost:3000"
	const path = "/app/api/email-alerts"
	const verify = "/app/api/email-verification"
	const inbox = path + "/recipients"
	const rules = path + "/rules"
	address := owner + "@example.invalid"
	payload := fmt.Sprintf(`{"email":%q}`, address)
	t.Setenv("BREVO_API_KEY", "")
	req("GET", path, "", "", "", origin, 401)
	req("GET", path, first, "", "", origin, 403)
	req("GET", path, first, "", "", origin, 403, other)
	req("GET", path, first, key, "", origin, 403, owner)
	req("GET", "/v1/email-alerts", "", legacy, "", origin, 404)
	req("GET", "/v1/email-alerts", "", key, "", origin, 403)
	admin := "/admin/workspace/" + visit + "/api/email-alerts"
	req("GET", admin, "", "", "", origin, 401, other)
	req("GET", admin, second, "", "", origin, 403, other)
	req("GET", admin, first, "", "", origin, 403)
	req("GET", admin, first, "", "", origin, 403, owner)
	req("GET", admin, first, "", "", origin, 403, other, other)
	req("GET", admin, first, key, "", origin, 403, other)
	req("GET", admin, first, "", "", origin, 200, other)
	req("POST", admin+"/recipients", first, "", payload, origin, 403, owner)
	req("POST", admin+"/recipients", first, "", payload, "https://bad.invalid", 403, other)
	req("POST", "/admin/workspace/"+visit+"/api/email-verification", first, "", "{}", origin, 404, other)
	req("GET", "/admin/workspace/"+visit+"/api/%65mail-alerts", first, "", "", origin, 404)
	req("POST", inbox, first, "", payload, origin, 503, owner)
	if !strings.Contains(req("GET", path, first, "", "", origin, 200, owner), `"configured":false`) {
		t.Fatal("missing provider")
	}
	t.Setenv("VERCEL_ENV", "")
	t.Setenv("OVERLINE_APP_ORIGIN", "https://pilot.example.invalid")
	t.Setenv("BREVO_SENDER_EMAIL", "alerts@example.invalid")
	t.Setenv("BREVO_API_KEY", "local-fixture")
	post := func(url, body string, status int) {
		t.Helper()
		req("POST", url, first, "", body, origin, status, owner)
	}
	type snapshot struct {
		Configured bool
		Recipients []struct {
			ID, Email string
			Verified  bool
		}
		Rules []struct {
			ID           string
			RecipientIDs []string
			Enabled      bool
		}
		Deliveries []struct{ ID, Event, State string }
	}
	get := func() snapshot {
		t.Helper()
		raw := req("GET", path, first, "", "", origin, 200, owner)
		var state snapshot
		if json.Unmarshal([]byte(raw), &state) != nil || !state.Configured || state.Recipients == nil || state.Rules == nil || state.Deliveries == nil || strings.Contains(raw, "token") || strings.Contains(raw, "payload") {
			t.Fatal("bad email overview")
		}
		return state
	}
	req("POST", inbox, first, "", payload, "https://bad.invalid", 403, owner)
	post(inbox, `{"email":"name <foo@example.com>"}`, 400)
	post(inbox, payload, 200)
	post(inbox, payload, 429)
	snap := get()
	if len(snap.Recipients) != 1 || snap.Recipients[0].Verified || len(snap.Deliveries) != 1 || snap.Deliveries[0].Event != "verify" {
		t.Fatal("expected one pending inbox")
	}
	if strings.Contains(req("GET", path, second, "", "", origin, 200, other), address) {
		t.Fatal("recipient crossed workspace")
	}
	id := snap.Recipients[0].ID
	settings := `"settings":{"offline":true,"cpu":90,"memory":91,"disk":95,"checks":true,"containers":true,"recovery":true,"sustain":1,"cooldown":5}`
	body := fmt.Sprintf(`{"name":"Server","source":"servers","targetId":"","recipientIds":[%q],%s}`, id, settings)
	post(rules, body, 404)
	token := strings.Repeat("A", 43)
	confirmation := fmt.Sprintf(`{"token":%q}`, token)
	seed := func(delta time.Duration) {
		exec("UPDATE overline.email_recipients SET token_hash=$3,expires=$4 WHERE workspace=$1 AND id=$2", owner, id, fmt.Sprintf("%x", sha256.Sum256([]byte(token))), time.Now().Add(delta).UnixMilli())
	}
	seed(-time.Second)
	req("POST", verify, "", "", confirmation, origin, 400)
	// Deliver the actual queued verification through a recording transport.
	sender := emaildelivery.New()
	jobs, err := sender.Claim(t.Context(), pool, owner, time.Now(), 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("claim invitation: %v", err)
	}
	var link string
	func() {
		original := http.DefaultTransport
		defer func() { http.DefaultTransport = original }()
		http.DefaultTransport = recordEmail(func(r *http.Request) (*http.Response, error) {
			var msg struct {
				TextContent string
				To          []struct{ Email string }
			}
			if r.URL.String() != "https://api.brevo.com/v3/smtp/email" || json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.To) != 1 || msg.To[0].Email != address {
				t.Fatal("incorrect invitation")
			}
			_, link, _ = strings.Cut(msg.TextContent, "https://pilot.example.invalid/app#verify-email=")
			return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(`{"messageId":"fake"}`)), Header: make(http.Header)}, nil
		})
		if err := jobs[0].Run(t.Context(), time.Now); err != nil {
			t.Fatal(err)
		}
	}()
	if len(link) != 43 || strings.Contains(req("GET", path, first, "", "", origin, 200, owner), link) {
		t.Fatal("expected private confirmation")
	}
	confirmation = fmt.Sprintf(`{"token":%q}`, link)
	req("GET", verify, "", "", "", origin, 404)
	req("POST", verify, "", "", confirmation, "https://bad.invalid", 403)
	req("POST", verify, "", "", confirmation, origin, 200)
	req("POST", verify, "", "", confirmation, origin, 400)
	if !get().Recipients[0].Verified {
		t.Fatal("confirmation was not persisted")
	}
	post(inbox, payload, 409)
	req("POST", rules, second, "", body, origin, 404, other)
	post(rules, strings.Replace(body, `"cpu":90`, `"cpu":101`, 1), 400)
	post(rules, strings.Replace(body, `"targetId":""`, `"targetId":"`+foreign+`"`, 1), 404)
	post(rules, body, 200)
	post(rules, body, 409)
	snap = get()
	if len(snap.Rules) != 1 || len(snap.Rules[0].RecipientIDs) != 1 || snap.Rules[0].RecipientIDs[0] != id {
		t.Fatal("expected one verified target")
	}
	rule := rules + "/" + snap.Rules[0].ID
	req("DELETE", inbox+"/"+id, first, "", "", origin, 409, owner)
	req("DELETE", rule, second, "", "", origin, 404, other)
	// The administrator's normal session belongs to owner. The visit belongs
	// to other. Reads, writes and audit entries must all use the visit.
	manage := func(method, suffix, body string, status int) string {
		t.Helper()
		return req(method, admin+suffix, first, "", body, origin, status, other)
	}
	if strings.Contains(manage("GET", "", "", 200), address) {
		t.Fatal("visit exposed home inbox")
	}
	manage("DELETE", "/rules/"+snap.Rules[0].ID, "", 404)
	manage("POST", "/rules", body, 404)
	manage("POST", "/recipients", fmt.Sprintf(`{"email":%q}`, other+"@example.invalid"), 200)
	var visited snapshot
	if json.Unmarshal([]byte(req("GET", path, second, "", "", origin, 200, other)), &visited) != nil || len(visited.Recipients) != 1 || visited.Recipients[0].Verified {
		t.Fatal("expected pending inbox in visited workspace")
	}
	recipient := visited.Recipients[0].ID
	visitBody := strings.Replace(body, id, recipient, 1)
	manage("POST", "/rules", visitBody, 404)
	exec("UPDATE overline.email_recipients SET token_hash=$3,expires=$4 WHERE workspace=$1 AND id=$2", other, recipient, fmt.Sprintf("%x", sha256.Sum256([]byte(token))), time.Now().Add(time.Minute).UnixMilli())
	proof := fmt.Sprintf(`{"token":%q}`, token)
	req("POST", "/admin/workspace/"+visit+"/api/email-verification", first, "", proof, origin, 404, other)
	manage("POST", "/rules", visitBody, 404)
	req("POST", verify, "", "", proof, origin, 200)
	req("POST", verify, "", "", proof, origin, 400)
	manage("POST", "/rules", visitBody, 200)
	if json.Unmarshal([]byte(manage("GET", "", "", 200)), &visited) != nil || len(visited.Rules) != 1 {
		t.Fatal("missing visit rule")
	}
	visitedRule := "/rules/" + visited.Rules[0].ID
	manage("POST", visitedRule+"/test", "{}", 200)
	manage("PATCH", visitedRule, `{"enabled":false}`, 200)
	manage("DELETE", visitedRule, "", 200)
	manage("DELETE", "/recipients/"+recipient, "", 200)
	for _, detail := range []string{"POST /email-alerts/recipients", "POST /email-alerts/rules", "POST /email-alerts/rules/test", "PATCH /email-alerts/rules", "DELETE /email-alerts/rules", "DELETE /email-alerts/recipients"} {
		var logged bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM overline.admin_audit WHERE actor=$1 AND target=$2 AND action='workspace request' AND detail=$3 AND decision='allow')`, owner, other, detail).Scan(&logged); err != nil || !logged {
			t.Fatalf("missing audit %s: %v", detail, err)
		}
	}
	post(rule+"/test", "{}", 200)
	post(rule+"/test", "{}", 429)
	req("PATCH", rule, first, "", `{"enabled":false}`, origin, 200, owner)
	post(rule+"/test", "{}", 409)
	snap = get()
	if snap.Rules[0].Enabled || len(snap.Deliveries) != 2 || snap.Deliveries[0].State != "cancelled" {
		t.Fatal("disable did not cancel test")
	}
	req("DELETE", rule, first, "", "", origin, 200, owner)
	otherID := uuid.NewString()
	exec("INSERT INTO overline.email_recipients(workspace,id,email,verified,created) VALUES($1,$2,'other@example.invalid',true,1)", owner, otherID)
	both := strings.Replace(body, "servers", "monitors", 1)
	post(rules, both, 400)
	both = strings.Replace(both, settings, `"settings":{"offline":false,"cpu":0,"memory":0,"disk":0,"checks":false,"containers":false,"recovery":true,"sustain":0,"cooldown":5}`, 1)
	both = strings.Replace(both, `"targetId":""`, `"targetId":"`+monitor+`"`, 1)
	both = strings.Replace(both, `"]`, `","`+otherID+`"]`, 1)
	post(rules, both, 200)
	snap = get()
	if len(snap.Rules) != 1 || len(snap.Rules[0].RecipientIDs) != 2 {
		t.Fatal("multiple recipients")
	}
	req("DELETE", rules+"/"+snap.Rules[0].ID, first, "", "", origin, 200, owner)
	req("DELETE", inbox+"/"+id, first, "", "", origin, 200, owner)
	req("DELETE", inbox+"/"+otherID, first, "", "", origin, 200, owner)
	if len(get().Recipients) != 0 || len(get().Deliveries) != 0 {
		t.Fatal("recipient removal left data behind")
	}
	post(inbox, payload, 429)
}

type recordEmail func(*http.Request) (*http.Response, error)

func (f recordEmail) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
