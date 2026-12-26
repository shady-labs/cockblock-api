package identity

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

// This fixture needs a privileged local connection solely to seed test users
// and remove audit rows. All HTTP calls use the restricted application role.
func TestAccountAndAdminLifecycle(t *testing.T) {
	runtimeURL, adminURL := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL"), os.Getenv("TEST_ADMIN_URL")
	if runtimeURL == "" || adminURL == "" {
		t.Skip("requires local disposable PostgreSQL and TEST_ADMIN_URL")
	}
	var target string
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	fixturePool := func(conn string) *pgxpool.Pool {
		loc, err := url.Parse(conn)
		if err != nil || (loc.Hostname() != "localhost" && loc.Hostname() != "127.0.0.1" && loc.Hostname() != "::1") || !strings.HasPrefix(loc.Path, "/cockblock_go_test") || loc.RawQuery != "" {
			t.Fatal("expected local disposable database")
		}
		if target != "" && target != loc.Host+loc.Path {
			t.Fatal("test database mismatch")
		}
		target = loc.Host + loc.Path
		store, err := postgres.Open(ctx, conn, os.Getenv("OVERLINE_DATABASE_CA"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store.Pool()
	}
	pool, admin := fixturePool(runtimeURL), fixturePool(adminURL)
	prefix := "id-" + uuid.NewString()[:8]
	owner, subject := prefix+"-owner", prefix+"-user"
	ownerToken, userToken, workspaceToken := opaque(), opaque(), "ovl_"+opaque()
	stamp := time.Now().UnixMilli()
	defer func() {
		cleanup, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		for _, sql := range []string{
			"DELETE FROM overline.admin_audit WHERE actor IN ($1,$2)",
			"DELETE FROM overline.app_users WHERE id IN ($1,$2)",
			"DELETE FROM overline.workspaces WHERE slug IN ($1,$2,$1||'-extra')",
		} {
			if _, err := admin.Exec(cleanup, sql, owner, subject); err != nil {
				t.Error(err)
			}
		}
	}()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for uid, token := range map[string]string{owner: ownerToken, subject: userToken} {
		exec("INSERT INTO overline.app_users(id,handle,name,created) VALUES($1,$1,'Identity fixture',$2)", uid, stamp)
		exec("INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES($1,$2,'Fixture',$3)", uid, digest(opaque()), stamp)
		exec("INSERT INTO overline.app_members(user_id,workspace,joined) VALUES($1,$1,$2)", uid, stamp)
		exec("INSERT INTO overline.app_sessions(token_hash,user_id,workspace,expires) VALUES($1,$2,$2,$3)", digest(token), uid, stamp+sessionLife.Milliseconds())
	}
	exec("INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES($1,$2,'Extra',$3)", owner+"-extra", digest(workspaceToken), stamp)
	var busy bool
	if err := admin.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM overline.platform_admins WHERE owner_since IS NOT NULL)").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if busy {
		t.Skip("an owner already exists in the disposable database")
	}
	exec("INSERT INTO overline.platform_admins(user_id,granted,owner_since) VALUES($1,$2,$2)", owner, stamp-1000)
	const origin = "https://browser.example"
	requests := 0
	app, err := New(pool, origin, func(w http.ResponseWriter, r *http.Request, slug string) {
		requests++
		if slug != subject || r.URL.Path != "/app/api/monitors" {
			t.Error("incorrect visit scope")
		}
		w.WriteHeader(204)
	})
	if err != nil {
		t.Fatal(err)
	}
	request := func(token, path string, body object, status int, extra ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		b, _ := json.Marshal(body)
		req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(b))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "__Host-overline-session", Value: token})
		}
		for _, c := range extra {
			req.AddCookie(c)
		}
		result := httptest.NewRecorder()
		app.ServeHTTP(result, req)
		if result.Code != status {
			t.Fatalf("%s %s returned %d expected %d", method, path, result.Code, status)
		}
		return result
	}
	parse := func(r *httptest.ResponseRecorder) object {
		t.Helper()
		var result object
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, kind := range []string{"register", "login"} {
		opts := request("", "/app/auth/"+kind+"/options", object{"name": "Test", "handle": prefix}, 200)
		data := parse(opts)
		if data["challenge"] == nil || data["timeout"] != float64(120000) {
			t.Fatal("options envelope changed")
		}
		if kind == "register" {
			extensions, _ := data["extensions"].(object)
			if extensions["credProps"] != true {
				t.Fatal("registration must request credential properties")
			}
			selection := data["authenticatorSelection"].(object)
			if selection["userVerification"] != "required" || selection["residentKey"] != "required" {
				t.Fatal("registration must require UV and discoverability")
			}
		} else if data["userVerification"] != "required" {
			t.Fatal("login UV must be required")
		}
		challenge := opts.Result().Cookies()[0]
		if challenge.Name != "__Host-overline-challenge" || challenge.MaxAge != 300 {
			t.Fatal("invalid challenge cookie")
		}
		code := 400
		if kind == "login" {
			code = 401
		}
		verify := "/app/auth/" + kind + "/verify"
		request("", verify, object{}, code, challenge)
		replay := request("", verify, object{}, 400, challenge)
		if !strings.Contains(replay.Body.String(), "expired") {
			t.Fatal("challenge reused")
		}
	}
	// Simulate a discoverable ES256 credential with user verification and no attestation.
	t.Run("passkey", func(t *testing.T) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		encode := base64.RawURLEncoding.EncodeToString
		id := make([]byte, 32)
		rand.Read(id)
		rp := sha256.Sum256([]byte("browser.example"))
		client := func(kind string, options object) []byte {
			b, e := json.Marshal(object{"type": "webauthn." + kind, "challenge": options["challenge"], "origin": origin})
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		credential := func(response object) object {
			return object{"id": encode(id), "rawId": encode(id), "type": "public-key", "response": response}
		}
		opts := request("", "/app/auth/register/options", object{"name": "Passkey", "handle": "pk" + prefix}, 200)
		data := parse(opts)
		user := data["user"].(object)["id"]
		cose, e := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: key.X.FillBytes(make([]byte, 32)), -3: key.Y.FillBytes(make([]byte, 32))})
		if e != nil {
			t.Fatal(e)
		}
		auth := append(rp[:], 0x45, 0, 0, 0, 0)
		auth = append(auth, make([]byte, 16)...)
		auth = append(auth, 0, 32)
		auth = append(auth, id...)
		auth = append(auth, cose...)
		att, e := cbor.Marshal(object{"fmt": "none", "attStmt": object{}, "authData": auth})
		if e != nil {
			t.Fatal(e)
		}
		registration := credential(object{"clientDataJSON": encode(client("create", data)), "attestationObject": encode(att)})
		registration["clientExtensionResults"] = object{"credProps": object{"rk": true}}
		created := request("", "/app/auth/register/verify", registration, 201, opts.Result().Cookies()[0])
		session := parse(request(created.Result().Cookies()[0].Value, "/app/auth/session", nil, 200))
		slug := session["workspace"].(object)["slug"]
		defer exec("DELETE FROM overline.workspaces WHERE slug=$1", slug)
		defer exec("DELETE FROM overline.app_users WHERE handle=$1", "pk"+prefix)
		defer exec("DELETE FROM overline.admin_audit WHERE actor IN (SELECT id FROM overline.app_users WHERE handle=$1)", "pk"+prefix)
		for _, status := range []int{401, 200} {
			login := request("", "/app/auth/login/options", object{}, 200)
			c := client("get", parse(login))
			hash := sha256.Sum256(c)
			flags := append(rp[:], 5, 0, 0, 0, 1)
			signed := sha256.Sum256(append(flags, hash[:]...))
			sig, e := ecdsa.SignASN1(rand.Reader, key, signed[:])
			if e != nil {
				t.Fatal(e)
			}
			if status == 401 {
				sig[len(sig)-1] ^= 1
			}
			body := credential(object{"clientDataJSON": encode(c), "authenticatorData": encode(flags), "signature": encode(sig), "userHandle": user})
			cookie := login.Result().Cookies()[0]
			request("", "/app/auth/login/verify", body, status, cookie)
			request("", "/app/auth/login/verify", body, 400, cookie)
		}
		token := created.Result().Cookies()[0].Value
		const backup = "/app/auth/passkeys/"
		request("", backup+"list", object{}, 401)
		request(token, backup+"delete", object{}, 404)
		cancelled := request(token, backup+"options", object{}, 200)
		proof := request(token, backup+"options", object{}, 200, cancelled.Result().Cookies()[0])
		request(token, backup+"register", object{}, 400, cancelled.Result().Cookies()[0])
		request(userToken, backup+"register", object{}, 400, proof.Result().Cookies()[0])
		assertion := func(options object, count byte) object {
			c := client("get", options)
			hash := sha256.Sum256(c)
			flags := append(rp[:], 5, 0, 0, 0, count)
			signed := sha256.Sum256(append(flags, hash[:]...))
			sig, e := ecdsa.SignASN1(rand.Reader, key, signed[:])
			if e != nil {
				t.Fatal(e)
			}
			return credential(object{"clientDataJSON": encode(c), "authenticatorData": encode(flags), "signature": encode(sig), "userHandle": user})
		}
		reg := request(token, backup+"register", assertion(parse(proof), 2), 200, proof.Result().Cookies()[0])
		request(token, backup+"register", object{}, 400, proof.Result().Cookies()[0])
		options := parse(reg)
		if options["authenticatorSelection"].(object)["userVerification"] != "required" || len(options["excludeCredentials"].([]any)) != 1 {
			t.Fatal("missing exclusion")
		}
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		rand.Read(id)
		cose, e = cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: key.X.FillBytes(make([]byte, 32)), -3: key.Y.FillBytes(make([]byte, 32))})
		if e != nil {
			t.Fatal(e)
		}
		auth = append(rp[:], 0x45, 0, 0, 0, 0)
		auth = append(auth, make([]byte, 16)...)
		auth = append(auth, 0, 32)
		auth = append(auth, id...)
		auth = append(auth, cose...)
		att, e = cbor.Marshal(object{"fmt": "none", "attStmt": object{}, "authData": auth})
		if e != nil {
			t.Fatal(e)
		}
		request(token, backup+"verify", credential(object{"clientDataJSON": encode(client("create", options)), "attestationObject": encode(att)}), 200, reg.Result().Cookies()[0])
		request(token, backup+"verify", object{}, 400, reg.Result().Cookies()[0])
		if len(parse(request(token, backup+"list", object{}, 200))["passkeys"].([]any)) != 2 {
			t.Fatal("missing backup")
		}
		login := request("", "/app/auth/login/options", object{}, 200)
		request("", "/app/auth/login/verify", assertion(parse(login), 1), 200, login.Result().Cookies()[0])
		exec("UPDATE overline.app_sessions SET expires=0 WHERE token_hash=$1", digest(token))
		request(token, backup+"options", object{}, 401)
	})
	request(ownerToken, "/app/auth/workspace/select", object{"slug": subject}, 404)
	request(ownerToken, "/app/auth/workspace/link", object{"key": workspaceToken}, 200)
	request(userToken, "/app/auth/workspace/link", object{"key": workspaceToken}, 409)
	if parse(request(ownerToken, "/app/api/workspace", nil, 200))["slug"] != owner+"-extra" {
		t.Fatal("link did not select workspace")
	}
	request(ownerToken, "/app/auth/workspace/select", object{"slug": owner}, 200)
	request(ownerToken, "/admin", nil, 204)
	request(userToken, "/admin/overview", nil, 403)
	overview := parse(request(ownerToken, "/admin/overview", nil, 200))
	if overview["canManageAdmins"] != true || overview["handle"] != owner {
		t.Fatal("owner not recognized")
	}
	const manage = "/admin/manage"
	request(ownerToken, manage, object{"action": "suspend", "target": owner}, 403)
	request(ownerToken, manage, object{"action": "policy", "target": subject, "monitors": 42, "hooks": 2, "servers": 1, "agentSignup": true, "webhookSignup": false}, 200)
	entry := parse(request(ownerToken, manage, object{"action": "enter", "target": subject}, 200))
	visit := "/admin/workspace/" + entry["id"].(string)
	request(ownerToken, visit, nil, 204)
	request(userToken, visit+"/context", nil, 403)
	if parse(request(ownerToken, visit+"/api/workspace", nil, 200))["slug"] != subject {
		t.Fatal("visit selected wrong workspace")
	}
	request(ownerToken, visit+"/api/monitors", object{}, 204)
	if requests != 1 {
		t.Fatal("wrong number of dashboard requests")
	}
	if parse(request(ownerToken, "/app/api/workspace", nil, 200))["slug"] != owner {
		t.Fatal("visit changed session")
	}
	request(ownerToken, manage, object{"action": "exit", "target": entry["id"]}, 200)
	ended := request(ownerToken, visit+"/api/monitors", object{}, 403)
	if ended.Header().Get("X-Visit-Ended") != "1" || requests != 1 {
		t.Fatal("expired visit reached dashboard")
	}
	var audited int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM overline.admin_audit WHERE actor=$1 AND target=$2 AND action='workspace request' AND detail='POST /monitors'", owner, subject).Scan(&audited); err != nil || audited != 1 {
		t.Fatal("missing visit write audit", err)
	}
	request(ownerToken, manage, object{"action": "grant-admin", "target": subject}, 200)
	request(userToken, "/admin/overview", nil, 401)
	exec("UPDATE overline.app_sessions SET expires=$1 WHERE token_hash=$2", time.Now().Add(sessionLife+time.Second).UnixMilli(), digest(userToken))
	request(userToken, "/admin/overview", nil, 200)
	request(userToken, manage, object{"action": "revoke-admin", "target": owner}, 403)
	request(ownerToken, manage, object{"action": "revoke-admin", "target": subject}, 200)
	request(userToken, "/admin/overview", nil, 403)
	request(ownerToken, manage, object{"action": "suspend", "target": subject}, 200)
	request(userToken, "/app/api/workspace", nil, 401)
	request(ownerToken, manage, object{"action": "restore", "target": subject}, 200)
	request(userToken, "/app/api/workspace", nil, 401)
	// Offboarding removes the account, never the audit identity. An expired
	// row remains in storage but no longer appears on the admin dashboard.
	request(userToken, "/admin/overview", nil, 403)
	exec("DELETE FROM overline.app_users WHERE id=$1", subject)
	mockSecret := "fixture-" + opaque()
	request(ownerToken, manage, object{"action": "grant-admin", "target": owner, "reason": mockSecret}, 403)
	exec("INSERT INTO overline.admin_audit(id,actor,action,target,detail,created) VALUES($1,$2,'enter',$3,'',$4)", uuid.NewString(), subject, "expired-fixture", stamp-91*24*60*60*1000)
	view := request(ownerToken, "/admin/overview", nil, 200)
	if strings.Contains(view.Body.String(), mockSecret) || strings.Contains(view.Body.String(), entry["id"].(string)) || strings.Contains(view.Body.String(), "expired-fixture") {
		t.Fatal("restricted audit data in overview")
	}
	seenAllowed, seenDenied, seenVisit := false, false, false
	for _, raw := range parse(view)["audit"].([]any) {
		row := raw.(object)
		switch {
		case row["actor"] == owner && row["action"] == "revoke-admin" && row["target"] == subject:
			seenAllowed = row["decision"] == "allow" && row["outcome"] == "applied"
		case row["actor"] == subject && row["action"] == "revoke-admin" && row["target"] == owner:
			seenDenied = row["handle"] == nil && row["decision"] == "deny" && row["outcome"] == "rejected"
		case row["actor"] == owner && row["action"] == "workspace request" && row["workspace"] == subject:
			seenVisit = row["outcome"] == "authorized" && row["decision"] == "allow"
		}
	}
	if !seenAllowed || !seenDenied || !seenVisit {
		t.Fatal("missing decision after offboarding", seenAllowed, seenDenied, seenVisit)
	}
	var retained, restricted bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM overline.admin_audit WHERE actor=$1 AND target='expired-fixture'),
		NOT has_table_privilege('overline.admin_audit','UPDATE,DELETE,TRUNCATE')`, subject).Scan(&retained, &restricted); err != nil || !retained || !restricted {
		t.Fatal("unexpected audit retention or runtime privileges", err)
	}
	request(ownerToken, "/app/auth/sign-out", object{}, 204)
	request(ownerToken, "/app/api/workspace", nil, 401)
}
