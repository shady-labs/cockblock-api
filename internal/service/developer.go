package service

import (
	"errors"
	"github.com/google/uuid"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/mcp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

var developerBearer = regexp.MustCompile(`^(?i:Bearer) (db[ka]_[a-zA-Z0-9_-]{43})$`)

// Scope checks precede the ordinary workspace handlers. No generic prefix
// for approvals, agent enrollment, account management or future resources.
func developerPermission(method, path string) string {
	if path == "/v1/workspace" && method == "GET" {
		return "workspace"
	}
	if path == "/mcp" {
		return "mcp"
	}
	if !strings.HasPrefix(path, "/v1/") || strings.ContainsAny(path, "%.") {
		return ""
	}
	resource, _, _ := strings.Cut(strings.TrimPrefix(path, "/v1/"), "/")
	switch resource {
	case "monitors", "incidents", "deployments":
	case "status-page":
		resource = "status"
	case "webhooks":
		resource = "alerts"
	case "deliveries":
		if method != "GET" {
			return ""
		}
		resource = "alerts"
	case "servers":
		if method != "GET" {
			return ""
		}
	default:
		return ""
	}
	switch method {
	case "GET":
		return resource + ":read"
	case "POST", "PATCH":
		return resource + ":write"
	}
	return ""
}

type workspaceHandler func(http.ResponseWriter, *http.Request, string)

func developerRequest(store *postgres.Store, w http.ResponseWriter, r *http.Request, workspace workspaceHandler) {
	key := developerBearer.FindStringSubmatch(r.Header.Get("Authorization"))
	const unauthorized = "A valid scoped developer key is required."
	if key == nil || len(r.Header.Values("Authorization")) != 1 {
		failure(w, 401, unauthorized)
		return
	}
	path := r.URL.EscapedPath()
	permission := developerPermission(r.Method, path)
	// Do not log raw URLs, arbitrary HTTP methods, headers or request bodies.
	operation := "Unsupported request"
	if permission == "mcp" {
		operation = "MCP request"
	} else if permission != "" {
		operation = r.Method + " " + permission
	}
	access, err := store.AuthorizeDeveloper(r.Context(), key[1], operation)
	switch {
	case errors.Is(err, postgres.ErrUnknownWorkspace):
		failure(w, 401, unauthorized)
		return
	case errors.Is(err, postgres.ErrDeveloperRateLimit):
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "Developer request limit reached. Retry in one minute.")
		return
	case err != nil:
		failure(w, 500, "Unexpected service error.")
		return
	}
	correlation := uuid.NewString()
	wrongClient := access.Client == "mcp" && path != "/mcp" || access.Client == "cli" && path == "/mcp"
	expected := r.Header.Values("X-Downbad-Workspace")
	if wrongClient || len(expected) != 0 && (len(expected) != 1 || expected[0] != access.Slug) {
		if path == "/mcp" {
			if err := store.RecordCall(r.Context(), access, correlation, "unknown", "deny", "denied"); err != nil {
				failure(w, 503, "Audit unavailable.")
				return
			}
		}
		failure(w, 403, "Client or workspace does not match this grant.")
		return
	}
	serve := func(out http.ResponseWriter, req *http.Request) {
		required := developerPermission(req.Method, req.URL.EscapedPath())
		if path == "/mcp" && req.Method != "GET" {
			failure(out, 403, "Only read access is available through MCP.")
			return
		}
		if required == "workspace" {
			apihttp.JSON(out, 200, access.WorkspaceAccess)
			return
		}
		if required == "" || !slices.Contains(access.Scopes, required) {
			failure(out, 403, "The key does not grant this operation.")
			return
		}
		workspace(out, req, access.Slug)
	}
	if path == "/mcp" {
		w.Header().Set("X-Downbad-Correlation", correlation)
		mcp.ServeWithHooks(w, r, access.Scopes, serve, mcp.Hooks{
			Audit: func(tool, decision, outcome string) error {
				return store.RecordCall(r.Context(), access, correlation, tool, decision, outcome)
			},
			Propose: func(action, target, value string) (any, error) {
				return store.Propose(r.Context(), access, correlation, action, target, value)
			},
		})
		return
	}
	serve(w, r)
}

func validMCPOrigin(values []string, configured string) bool {
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 || values[0] == "" {
		return false
	}
	return values[0] == strings.TrimSuffix(configured, "/") || values[0] == "https://cockblock.vercel.app" || values[0] == "https://overline-pilot.vercel.app"
}
