// Package emaildelivery sends transactional alerts through the configured Brevo
// account. Only the worker can select a transport or destination.
package emaildelivery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
)

type Settings struct {
	Offline    bool `json:"offline"`
	CPU        int  `json:"cpu"`
	Memory     int  `json:"memory"`
	Disk       int  `json:"disk"`
	Checks     bool `json:"checks"`
	Containers bool `json:"containers"`
	Recovery   bool `json:"recovery"`
	Sustain    int  `json:"sustain"`
	Cooldown   int  `json:"cooldown"`
}

type Payload struct {
	Resource string   `json:"resource"`
	Name     string   `json:"name"`
	Problems []string `json:"problems,omitempty"`
	Since    int64    `json:"since,omitempty"`
}

type delivery struct {
	id, recipient, address, event, lease string
	created                              int64
	attempts                             int
	data                                 Payload
}

type Sender struct {
	key, from, origin string
	client            *http.Client
}

// New returns nil for incomplete or non-production Vercel environments.
func New() *Sender {
	if env := os.Getenv("VERCEL_ENV"); env != "" && env != "production" {
		return nil
	}
	key := strings.TrimSpace(os.Getenv("BREVO_API_KEY"))
	from := strings.TrimSpace(os.Getenv("BREVO_SENDER_EMAIL"))
	origin, err := url.Parse(strings.TrimSpace(os.Getenv("OVERLINE_APP_ORIGIN")))
	addr, addrErr := mail.ParseAddress(from)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" || origin.User != nil || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") || key == "" || strings.ContainsAny(key, "\r\n") || addrErr != nil || addr.Address != from {
		return nil
	}
	return &Sender{key: key, from: from, origin: "https://" + origin.Host, client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func Configured() bool { return New() != nil }

// Derive the same one-time proof for retries without ever storing its raw value.
// Rotating the key invalidates outstanding retries. Each resend has a new ID.
func (s *Sender) verificationToken(workspace, id string) string {
	mac := hmac.New(sha256.New, []byte(s.key))
	fmt.Fprintf(mac, "downbad-email-verify-v1\x00%s\x00%s", workspace, id)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Only display a short resource label. Exclude links, control characters,
// markup, user-authored content, endpoint paths, and probe details.
func label(input string) string {
	var b strings.Builder
	for _, r := range input {
		if b.Len() >= 96 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune(" _-", r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

type content struct {
	Title, Body, CTA, Link, Time    string
	Origin, Workspace, Expiry, Note string
}

//go:embed alert.html
var alertTemplate string

var htmlEmail = template.Must(template.New("alert").Parse(alertTemplate))

func (c content) plainText() string {
	lines := []string{c.Title, "", c.Body}
	if c.Expiry != "" {
		lines = append(lines, "This link expires at "+c.Expiry+".")
	}
	if c.Note != "" {
		lines = append(lines, "", c.Note)
	}
	return strings.Join(append(lines, "", c.Workspace+" · "+c.Time, "", c.CTA, c.Link), "\n")
}

func (s *Sender) render(workspace string, d delivery) (content, error) {
	created := time.UnixMilli(d.created).UTC()
	c := content{
		Origin: s.origin, Workspace: label(workspace), Time: created.Format("02 Jan 2006 15:04 UTC"),
		CTA: "Manage alerts", Link: s.origin + "/app#alerts",
	}
	switch d.event {
	case "verify":
		c.Title = "Confirm email alerts"
		c.Body = "To receive alerts from the " + c.Workspace + " workspace, open the request and select “Verify email”."
		c.Expiry = created.Add(verificationLifetime).Format("15:04 UTC on 02 Jan 2006")
		c.Note = "If you didn’t expect this request, ignore this email. Verifying your address doesn’t grant workspace access."
		c.CTA = "Review request"
		c.Link = s.origin + "/app#verify-email=" + s.verificationToken(workspace, d.id)
	case "test":
		c.Title = "Test notification"
		c.Body = "This is a test from the " + c.Workspace + " workspace. No incident was opened."
	case "down", "recovery", "infrastructure", "infrastructure_recovery":
		name := label(d.data.Name)
		if name == "" {
			name = "Resource"
		}
		if d.event == "down" || d.event == "recovery" {
			c.CTA = "View monitors"
			c.Link = s.origin + "/app#monitors"
		} else {
			c.CTA = "View infrastructure"
			c.Link = s.origin + "/app#infrastructure"
		}
		switch d.event {
		case "down":
			c.Title = name + " is down"
			c.Body = "Availability checks detected an outage."
		case "infrastructure":
			c.Title = name + " needs attention"
			c.Body = strings.Join(d.data.Problems, ", ")
		default:
			c.Title = name + " has recovered"
			c.Body = "All clear."
			if d.data.Since > 0 && d.created >= d.data.Since {
				c.Body = "We observed the issue for " + (time.Duration(d.created-d.data.Since) * time.Millisecond).Round(time.Second).String() + "."
			}
		}
	default:
		return content{}, fmt.Errorf("invalid email event")
	}
	return c, nil
}

type result struct {
	accepted, retry bool
	detail          string
}

func (s *Sender) send(ctx context.Context, workspace string, d delivery) result {
	c, err := s.render(workspace, d)
	var html bytes.Buffer
	if err != nil || htmlEmail.Execute(&html, c) != nil {
		return result{detail: "Invalid message"}
	}
	body, err := json.Marshal(map[string]any{
		"sender":      map[string]string{"email": s.from, "name": "down bad"},
		"to":          []map[string]string{{"email": d.address}},
		"headers":     map[string]string{"idempotencyKey": d.id},
		"subject":     "down bad · " + c.Title,
		"textContent": c.plainText(),
		"htmlContent": html.String(),
	})
	if err != nil {
		return result{detail: "Invalid message"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.brevo.com/v3/smtp/email", bytes.NewReader(body))
	if err != nil {
		return result{detail: "Invalid request"}
	}
	req.Header.Set("api-key", s.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return result{retry: true, detail: "Email provider unavailable"}
	}
	defer res.Body.Close()
	// Never echo provider errors, headers or message IDs to the dashboard or logs.
	var ack struct {
		MessageID string `json:"messageId"`
	}
	if res.StatusCode == http.StatusCreated && json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&ack) == nil && ack.MessageID != "" {
		return result{accepted: true, detail: "Accepted by Brevo"}
	}
	if res.StatusCode == 429 || res.StatusCode == 408 || res.StatusCode >= 500 {
		return result{retry: true, detail: "Email provider busy"}
	}
	return result{detail: "Email provider did not confirm acceptance"}
}
