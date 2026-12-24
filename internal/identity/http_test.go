package identity

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOriginAndCookiePolicy(t *testing.T) {
	t.Setenv("VERCEL", "1")
	for _, bad := range []string{"", "http://other.test", "https://user@example.test", "https://example.test/path", "https://example.test?redirect=1"} {
		if _, err := New(nil, bad, nil); err == nil {
			t.Errorf("accepted invalid origin %q", bad)
		}
	}
	for _, origin := range []string{"http://localhost:3000", "https://example.test"} {
		app, err := New(nil, origin, nil)
		if err != nil {
			t.Fatal(err)
		}
		h := app.(*handler)
		for _, path := range []string{"/app/api/monitors", "/admin/manage", "/app/auth/login/options"} {
			for _, other := range []string{"", "null", origin + ".other.example"} {
				req := httptest.NewRequest("POST", path, nil)
				req.Header.Set("Origin", other)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != 403 {
					t.Errorf("%s returned %d without exact origin", path, rec.Code)
				}
			}
		}
		for path, want := range map[string]int{"/admin": 302, "/app/api/workspace": 401, "/app/auth/session": 200, "/admin/overview": 401, "/admin/workspace/visit/context": 401} {
			req := httptest.NewRequest("GET", path, nil)
			req.AddCookie(&http.Cookie{Name: h.sessionName, Value: "invalid"})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != want {
				t.Fatalf("%s got %d want %d", path, rec.Code, want)
			}
			if path == "/admin" && rec.Header().Get("Location") != "/app?admin-login" {
				t.Error("wrong admin redirect")
			}
			if strings.HasPrefix(path, "/admin/workspace/") && rec.Header().Get("X-Visit-Ended") != "1" {
				t.Error("missing visit termination header")
			}
		}
		rec := httptest.NewRecorder()
		h.setCookie(rec, h.sessionName, opaque(), sessionLife)
		cookie := rec.Result().Cookies()[0]
		secure := strings.HasPrefix(origin, "https:")
		if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure != secure || cookie.Path != "/" || cookie.Domain != "" ||
			cookie.MaxAge != 604800 || strings.HasPrefix(cookie.Name, "__Host-") != secure {
			t.Error("incorrect cookie policy")
		}
	}
}

func TestAccountInputAndRequestLimits(t *testing.T) {
	user, err := createInput([]byte(`{"name":" Test ","handle":" USER_123 ","id":"spoof"}`))
	if err != nil || user.Name != "Test" || user.Handle != "user_123" || user.ID == "spoof" {
		t.Fatal("account data was not normalized")
	}
	for _, input := range []string{`{}`, `{"name":"ok","handle":"b@"}`, `{"name":"` + strings.Repeat("🦊", 31) + `","handle":"test"}`} {
		if _, err := createInput([]byte(input)); err == nil {
			t.Error("accepted invalid account")
		}
	}
	for input, want := range map[string]int{"  ": 400, `"text"`: 400, `{"name":`: 400, strings.Repeat(" ", 4097): 413} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(input))
		req.Header.Set("Content-Type", "application/json")
		if _, err := requestBody(req, 4096); err == nil || err.(*failure).status != want {
			t.Errorf("expected %d got %v", want, err)
		}
	}
}
