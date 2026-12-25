package features

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const testKey = "disposable-fixture-only"
const ghEvent = `{"installation":{"id":1},"repository":{"id":2},"deployment":{"id":3,"environment":"production","sha":"abc1234"},"deployment_status":{"state":"success","created_at":"2025-01-01T00:00:00Z"}}`
const vcEvent = `{"type":"deployment.succeeded","createdAt":1700000000000,"payload":{"team":{"id":"team"},"project":{"id":"project"},"target":null,"deployment":{"id":"dpl","meta":{"githubCommitSha":"aabbccdd"}}}}`

var fixtures = []deploymentBinding{{"github", "1", "2", "hook-demo", testKey}, {"vercel", "team", "project", "hook-demo", testKey}}

func signed(p, body string) *http.Request {
	r := httptest.NewRequest("POST", "/hooks/deployments/"+p, strings.NewReader(body))
	h := hmac.New(sha256.New, []byte(testKey))
	header, prefix := "X-Hub-Signature-256", "sha256="
	if p == "vercel" {
		h = hmac.New(sha1.New, []byte(testKey))
		header, prefix = "X-Vercel-Signature", ""
	} else {
		r.Header.Set("X-GitHub-Event", "deployment_status")
	}
	h.Write([]byte(body))
	r.Header.Set(header, prefix+hex.EncodeToString(h.Sum(nil)))
	return r
}
func TestBindings(t *testing.T) {
	for p, b := range map[string]string{"github": ghEvent, "vercel": vcEvent} {
		h := signed(p, b).Header
		slug, d, s := verifyRelease(p, h, []byte(b), fixtures, time.Now())
		if s != 200 || slug != "hook-demo" || !strings.HasPrefix(d.source, p+":") {
			t.Fatal(p, s)
		}
		for _, set := range [][]deploymentBinding{nil, append(fixtures, fixtures...)} {
			if _, _, s = verifyRelease(p, h, []byte(b), set, time.Now()); s != 403 {
				t.Fatal(s)
			}
		}
		if _, _, s = verifyRelease(p, h, []byte(b+" "), fixtures, time.Now()); s != 403 {
			t.Fatal("invalid signature")
		}
	}
	failed := strings.Replace(ghEvent, "success", "failure", 1)
	if _, _, s := verifyRelease("github", signed("github", failed).Header, []byte(failed), fixtures, time.Now()); s != 204 {
		t.Fatal(s)
	}
}
func TestImportReleases(t *testing.T) {
	raw := os.Getenv("OVERLINE_GO_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("disposable database required")
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() != "127.0.0.1" || u.Path != "/cockblock_go_test" {
		t.Fatal("unsafe fixture")
	}
	ctx := t.Context()
	s, e := postgres.Open(ctx, raw, os.Getenv("OVERLINE_DATABASE_CA"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	pool := s.Pool()
	if _, e = pool.Exec(ctx, "INSERT INTO overline.workspaces(slug,token_hash,name,created) VALUES('hook-demo','hook-test','test',0)"); e != nil {
		t.Fatal(e)
	}
	defer pool.Exec(ctx, "DELETE FROM overline.workspaces WHERE slug='hook-demo'")
	data, _ := json.Marshal(fixtures)
	t.Setenv("DOWNBAD_DEPLOYMENT_BINDINGS", string(data))
	for _, p := range []string{"github", "vercel", "github"} {
		b := ghEvent
		if p == "vercel" {
			b = vcEvent
		}
		w := httptest.NewRecorder()
		ProviderHook(w, signed(p, b), pool)
		if w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	var envs string
	if e = pool.QueryRow(ctx, "SELECT string_agg(environment,',' ORDER BY created DESC) FROM overline.deployments WHERE workspace='hook-demo'").Scan(&envs); e != nil || envs != "production,preview" {
		t.Fatal(e, envs)
	}
}
