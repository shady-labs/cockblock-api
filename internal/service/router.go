// Package service wires the browser, agent, public and workspace APIs to one pool.
package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"

	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/shady-labs/cockblock-api/internal/agents"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/features"
	"github.com/shady-labs/cockblock-api/internal/identity"
	"github.com/shady-labs/cockblock-api/internal/mcp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"github.com/shady-labs/cockblock-api/internal/publicapi"
	"github.com/shady-labs/cockblock-api/internal/worker"
)

var bearer = regexp.MustCompile("(?i)^Bearer (ovl_[a-zA-Z0-9_-]{43})$")

func same(expected, actual string) bool {
	a, b := sha256.Sum256([]byte(expected)), sha256.Sum256([]byte(actual))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}
func receiver(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("overline-pilot-alert-receiver:v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func failure(w http.ResponseWriter, status int, msg string) {
	if status == 401 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="overline"`)
	}
	apihttp.JSON(w, status, map[string]string{"error": msg})
}

func New(store *postgres.Store, jobs *worker.Worker, origin, secret string, logger *slog.Logger) (http.Handler, error) {
	pool := store.Pool()
	agent := agents.Server{Pool: pool}
	workspace := func(w http.ResponseWriter, r *http.Request, slug string) {
		path := r.URL.EscapedPath()
		if path == "/v1/servers" || strings.HasPrefix(path, "/v1/servers/") {
			agent.Serve(w, r, slug)
			return
		}
		features.Serve(w, r, pool, slug)
	}
	browser, err := identity.New(pool, origin, func(w http.ResponseWriter, r *http.Request, slug string) {
		suffix, ok := strings.CutPrefix(r.URL.EscapedPath(), "/app/api/")
		if !ok || slug == "" || strings.Contains(suffix, "%") {
			failure(w, 404, "Resource not found.")
			return
		}
		// Associations are dashboard-only. Never map them onto the bearer API.
		if suffix == "email-alerts" || strings.HasPrefix(suffix, "email-alerts/") {
			if len(r.Header.Values("Authorization")) != 0 {
				failure(w, http.StatusForbidden, "Use a dashboard session.")
				return
			}
			features.ServeEmailAlerts(w, r, pool, slug)
			return
		}
		if suffix == "links" {
			if len(r.Header.Values("Authorization")) != 0 {
				failure(w, http.StatusForbidden, "Use a dashboard session.")
				return
			}
			features.ServeDashboardLinks(w, r, pool, slug)
			return
		}
		req := r.Clone(r.Context())
		req.URL.Path = "/v1/" + suffix
		req.URL.RawPath = ""
		if req.URL.Path == "/v1/servers" || strings.HasPrefix(req.URL.Path, "/v1/servers/") {
			agent.Dashboard(w, req, slug)
			return
		}
		workspace(w, req, slug)
	})
	if err != nil {
		return nil, err
	}
	receiverPath := "/internal/test-alert/" + receiver(secret)
	radar := radarHandler(store.Radar)
	routes := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		switch {
		case path == "/hooks/deployments/github" || path == "/hooks/deployments/vercel":
			features.ProviderHook(w, r, pool)
		case path == "/v1/authorization/start" || path == "/v1/authorization/poll":
			identity.Device(w, r, pool)
		case path == "/v1/radar" && r.Method == "GET":
			radar(w, r)
		case strings.HasPrefix(path, "/app/") || path == "/admin" || strings.HasPrefix(path, "/admin/"):
			browser.ServeHTTP(w, r)
		case secret != "" && r.Method == "POST" && strings.HasPrefix(path, "/internal/"):
			if same(receiverPath, path) {
				w.WriteHeader(204)
				return
			}
			if path != "/internal/tick" || !same("Bearer "+secret, r.Header.Get("Authorization")) {
				w.WriteHeader(404)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
			defer cancel()
			if err := jobs.Tick(ctx); err != nil {
				logger.Error("Scheduled worker failed")
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(204)
		case path == "/v1/agent/updates" || r.Method == "POST" && (path == "/v1/agent/report" || path == "/v1/agent/claim"):
			agent.Serve(w, r, "")
		case path == "/openapi.json" && r.Method == "GET":
			mcp.OpenAPI(w, r)
		case path == "/mcp" && !validMCPOrigin(r.Header.Values("Origin"), origin):
			failure(w, 403, "Unrecognized MCP origin.")
		case path == "/mcp" || strings.HasPrefix(path, "/v1/") && developerBearer.MatchString(r.Header.Get("Authorization")):
			developerRequest(store, w, r, workspace)
		case strings.HasPrefix(path, "/v1/"):
			key := bearer.FindStringSubmatch(r.Header.Get("Authorization"))
			const unauthorized = "A valid workspace API key is required."
			if key == nil {
				failure(w, 401, unauthorized)
				return
			}
			access, err := store.ResolveWorkspace(r.Context(), key[1])
			if errors.Is(err, postgres.ErrUnknownWorkspace) {
				failure(w, 401, unauthorized)
				return
			}
			if err != nil {
				failure(w, 500, "Unexpected service error.")
				return
			}
			if path == "/v1/workspace" && r.Method == "GET" {
				apihttp.JSON(w, 200, access)
				return
			}
			workspace(w, r, access.Slug)
		default:
			failure(w, 404, "Resource not found.")
		}
	})
	return publicapi.New(store, logger, secret != "", routes), nil
}
