package emaildelivery

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixture(t *testing.T) *Sender {
	t.Helper()
	t.Setenv("VERCEL_ENV", "")
	t.Setenv("OVERLINE_APP_ORIGIN", "https://app.example.invalid")
	t.Setenv("BREVO_API_KEY", "fixture")
	t.Setenv("BREVO_SENDER_EMAIL", "sender@example.invalid")
	s := New()
	if s == nil {
		t.Fatal("fixture config rejected")
	}
	s.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected HTTP call"); return nil, nil })
	return s
}

func TestDisabled(t *testing.T) {
	fixture(t)
	for key, value := range map[string]string{"BREVO_API_KEY": "", "VERCEL_ENV": "preview", "OVERLINE_APP_ORIGIN": "http://example.invalid", "BREVO_SENDER_EMAIL": "a@example.invalid\r\nb@example.invalid"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if Configured() {
				t.Fatal("unexpected provider")
			}
		})
	}
}

func TestBrevo(t *testing.T) {
	s := fixture(t)
	d := delivery{event: "verify", address: "to@example.invalid", id: "260043fa-549b-4c36-b093-695cf2c319d3"}
	proof := s.verificationToken("tenant", d.id)
	if proof == s.verificationToken("other", d.id) || proof == s.verificationToken("tenant", "other") {
		t.Fatal("proof not scoped")
	}
	for _, status := range []int{201, 301, 400, 429, 500} {
		calls := 0
		s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.URL.String() != "https://api.brevo.com/v3/smtp/email" || r.Header.Get("api-key") != "fixture" {
				t.Fatal("request boundary")
			}
			var req struct {
				TextContent, HTMLContent string
				To                       []struct{ Email string }
				Headers                  map[string]string
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if len(req.To) != 1 || req.To[0].Email != d.address || req.Headers["idempotencyKey"] != d.id {
				t.Fatal("wrong destination or key")
			}
			for _, body := range []string{req.TextContent, req.HTMLContent} {
				if !strings.Contains(body, "https://app.example.invalid/app#verify-email="+proof) || !strings.Contains(body, "tenant") || strings.Contains(body, "fixture") {
					t.Fatal("invalid verification body")
				}
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Location": []string{"https://never.example.invalid"}}, Body: io.NopCloser(strings.NewReader(`{"messageId":"private","error":"private"}`))}, nil
		})
		got := s.send(t.Context(), "tenant", d)
		if calls != 1 || got.accepted != (status == 201) || got.retry != (status == 429 || status == 500) || strings.Contains(got.detail, "private") {
			t.Fatalf("status %d: %+v", status, got)
		}
	}
}

func TestTemplates(t *testing.T) {
	s := fixture(t)
	for _, event := range []string{"test", "down", "infrastructure", "infrastructure_recovery", "recovery"} {
		d := delivery{event: event, created: 120001, data: Payload{Name: "host\r\n<a href='https://evil.invalid'>", Since: 1}}
		c, err := s.render("tenant", d)
		if err != nil || strings.ContainsAny(c.Title, "\n\r<>.") || !strings.HasPrefix(c.Link, "https://app.example.invalid/app#") {
			t.Fatal("unsafe template")
		}
		if strings.HasSuffix(event, "recovery") && !strings.Contains(c.Body, "2m0s") {
			t.Fatal("missing duration")
		}
	}
}
