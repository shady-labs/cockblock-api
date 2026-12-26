package emaildelivery

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEmailLayouts(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 12, 26, 23, 45, 0, 0, time.UTC)
	for _, event := range []string{"verify", "test", "down", "recovery", "infrastructure", "infrastructure_recovery"} {
		t.Run(event, func(t *testing.T) {
			d := delivery{event: event, created: now.UnixMilli(), id: "example-only", data: Payload{
				Name: "checkout-api", Since: now.Add(-7*time.Minute - 42*time.Second).UnixMilli(),
				Problems: []string{"CPU at or above 90%", "Private check failed"},
			}}
			c, err := s.render("pilot", d)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err = htmlEmail.Execute(&buf, c); err != nil {
				t.Fatal(err)
			}
			html, plain := buf.String(), c.plainText()
			for _, field := range []string{c.Title, c.Body, c.Time, c.CTA, c.Link, c.Workspace} {
				if field == "" || !strings.Contains(html, field) || !strings.Contains(plain, field) {
					t.Fatal("missing message content")
				}
			}
			if strings.Count(html, "href=") != 1 || strings.Count(html, "src=") != 2 || strings.Count(html, c.Link) != 1 || strings.Count(plain, c.Link) != 1 {
				t.Fatal("unexpected link or image count")
			}
			for _, name := range []string{"logo", "bot"} {
				if !strings.Contains(html, `src="https://app.example.invalid/assets/email-`+name+`-v1.png"`) {
					t.Fatal("unexpected artwork URL")
				}
			}
			if event == "verify" {
				if c.Expiry != "00:15 UTC on 27 Dec 2026" || c.Note == "" || !strings.Contains(html, c.Expiry) || !strings.Contains(plain, c.Expiry) || !strings.HasSuffix(plain, c.Link) {
					t.Fatal("confirmation details")
				}
				// No usable proof in the optional local design preview.
				html = strings.Replace(html, c.Link, "#sample-only", 1)
			} else if c.Expiry != "" || strings.Contains(html, "verify-email") {
				t.Fatal("unexpected confirmation")
			}
			if dir := os.Getenv("BRAND_PREVIEW_DIR"); dir != "" {
				if err := os.WriteFile(filepath.Join(dir, event+".html"), []byte(html), 0600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
