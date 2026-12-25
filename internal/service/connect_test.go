package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func checkDesktop(t *testing.T, request assistantRequest, exec func(string, ...any), owner, other, first, second string) {
	t.Helper()
	const origin = "http://localhost:3000"
	const start = "/v1/authorization/start"
	const machine = `{"client":"machine","access":"enroll","platform":"windows","name":"test-desktop"`
	proof := strings.Repeat("A", 43)
	sum := sha256.Sum256([]byte(proof))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	callback := fmt.Sprintf(`,"port":54211,"challenge":%q}`, challenge)
	for _, body := range []string{
		machine + `,"port":1024}`, machine + `,"challenge":"` + challenge + `"}`,
		machine + strings.Replace(callback, "54211", "1023", 1), machine + strings.Replace(callback, "54211", "65536", 1),
		machine + strings.Replace(callback, challenge, "bad", 1), `{"client":"mcp","access":"read"` + callback,
	} {
		request("POST", start, "", "", body, "", 400)
	}

	for _, mode := range []string{"service-first", "duplicate", "report-first", "install-failed", "lost-reply"} {
		var login struct {
			ID, Verifier, Code string
			Desktop            bool
		}
		raw := request("POST", start, "", "", machine+callback, "", 200)
		if json.Unmarshal([]byte(raw), &login) != nil || !login.Desktop || len(login.Code) != 8 {
			t.Fatal("desktop support missing")
		}
		path := "/app/api/developers/requests/" + login.ID
		stage := func(want string) {
			t.Helper()
			body := request("GET", path, first, "", "", origin, 200, owner)
			var metadata struct {
				Stage, ServerID, Workspace, Name string
				Port                             int
			}
			if json.Unmarshal([]byte(body), &metadata) != nil || metadata.Stage != want || metadata.Workspace != owner || metadata.Name != "test-desktop" {
				t.Fatalf("expected %s stage, got %s", want, metadata.Stage)
			}
			if (want == "" && metadata.Port != 54211) || (want != "" && metadata.Port != 0) || ((metadata.ServerID != "") != (want != "" && want != "approved" && mode != "duplicate")) {
				t.Fatal("invalid enrollment metadata")
			}
			for _, s := range []string{login.Code, login.Verifier, proof, challenge, "ovi_", "ova_", "grantMinutes"} {
				if strings.Contains(body, s) {
					t.Fatal("enrollment detail leakage")
				}
			}
		}
		approve := func(slug, code, p string, status int) {
			t.Helper()
			request("POST", path, first, "", fmt.Sprintf(`{"workspace":%q,"decision":"approve","code":%q,"proof":%q}`, slug, code, p), origin, status)
		}
		poll := func(progress string, status int) string {
			t.Helper()
			return request("POST", "/v1/authorization/poll", "", "", fmt.Sprintf(`{"id":%q,"client":"machine","verifier":%q,"progress":%q}`, login.ID, login.Verifier, progress), "", status)
		}
		stage("")
		approve(other, "", proof, 403)
		approve(owner, "", strings.Repeat("B", 43), 400)
		approve(owner, login.Code, proof, 400)
		if mode == "report-first" {
			approve(owner, login.Code, "", 200)
		} else {
			approve(owner, "", proof, 200)
		}
		approve(owner, "", proof, 410)
		stage("approved")
		request("GET", path, second, "", "", origin, 410, other)
		poll("running", 400)
		if mode == "duplicate" {
			poll("", 409)
			stage("failed")
			exec("DELETE FROM overline.device_requests WHERE id=$1", login.ID)
			exec("DELETE FROM overline.servers WHERE workspace=$1 AND name='test-desktop'", owner)
			continue
		}
		var ticket struct{ Install string }
		if json.Unmarshal([]byte(poll("", 200)), &ticket) != nil || !strings.HasPrefix(ticket.Install, "ovi_") {
			t.Fatal("missing install ticket")
		}
		stage("installing")
		if mode == "lost-reply" {
			if !strings.Contains(poll("", 200), "unclaimed") {
				t.Fatal("lost ticket needs manual recovery")
			}
			var row struct{ ServerID string }
			if json.Unmarshal([]byte(request("GET", path, first, "", "", origin, 200, owner)), &row) != nil || row.ServerID == "" {
				t.Fatal("missing original server")
			}
			recoverPath := "/app/api/servers/" + row.ServerID + "/recover"
			body := `{"expectedName":"test-desktop"}`
			request("POST", recoverPath, first, "", body, origin, 409, owner)
			exec("UPDATE overline.servers SET created=0 WHERE workspace=$1 AND id=$2", owner, row.ServerID)
			request("POST", recoverPath, second, "", body, origin, 409, other)
			request("POST", recoverPath, first, "", `{"expectedName":"changed"}`, origin, 409, owner)
			request("POST", recoverPath, first, "", body, origin, 204, owner)
			request("POST", recoverPath, first, "", body, origin, 409, owner)
			request("POST", "/v1/agent/claim", "", ticket.Install, "", "", 401)
			exec("DELETE FROM overline.device_requests WHERE id=$1", login.ID)
			continue
		}
		poll("running", 409)
		poll("reported", 400)
		if mode == "install-failed" {
			poll("failed", 200)
			if !strings.Contains(poll("", 200), "failed") {
				t.Fatal("failed installation retried")
			}
			stage("failed")
		} else {
			token := request("POST", "/v1/agent/claim", "", ticket.Install, "", "", 200)
			stage("claimed")
			if mode == "service-first" {
				if !strings.Contains(poll("running", 200), "waiting") {
					t.Fatal("local service alone cannot complete enrollment")
				}
				stage("running")
			}
			request("POST", "/v1/agent/report", "", token, `{"os":"windows","kernel":"fixture","arch":"amd64","cores":2,"uptime":10,"cpu":5,"memory":100,"memoryUsed":20,"disk":100,"diskUsed":60,"tx":0,"rx":0}`, "", 204)
			if mode == "report-first" && !strings.Contains(poll("", 200), "waiting") {
				t.Fatal("report alone cannot complete desktop enrollment")
			}
			if !strings.Contains(poll("running", 200), "reported") {
				t.Fatal("missing final verification")
			}
			stage("reported")
		}
		exec("UPDATE overline.device_requests SET expires=0 WHERE id=$1", login.ID)
		request("GET", path, first, "", "", origin, 410, owner)
		exec("DELETE FROM overline.device_requests WHERE id=$1", login.ID)
		if mode != "service-first" {
			exec("DELETE FROM overline.servers WHERE workspace=$1 AND name='test-desktop'", owner)
		}
	}
}
