package monitorapi

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

var sessionToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// WithDashboard exposes the same three monitor reads to existing opaque
// sessions. Passkey ceremonies, session writes, and admin routes are separate.
func (h *Handler) WithDashboard(store DashboardStore, origin string) (http.Handler, error) {
	name, err := dashboardCookie(origin)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestPath := r.URL.EscapedPath()
		if r.Method == http.MethodGet && (requestPath == "/app/auth/session" || requestPath == "/app/auth/session/") {
			h.session(w, r, store, name)
			return
		}
		path, mounted := strings.CutPrefix(requestPath, "/app/api/")
		if !mounted {
			h.ServeHTTP(w, r)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		path = "/v1/" + path
		match := monitorPath.FindStringSubmatch(path)
		list := path == "/v1/monitors"
		if r.Method != http.MethodGet || (!list && match == nil) {
			apihttp.JSON(w, http.StatusNotFound, errorBody{"Resource not found."})
			return
		}
		token := dashboardSession(r.Header.Get("Cookie"), name)
		if token == "" {
			unauthorized(w, true)
			return
		}
		h.read(w, r, list, match, func(read func(WorkspaceReader) error) error {
			return store.ReadDashboard(r.Context(), token, h.now().UnixMilli(), read)
		}, true)
	}), nil
}

func (h *Handler) session(w http.ResponseWriter, r *http.Request, store DashboardStore, name string) {
	token := dashboardSession(r.Header.Get("Cookie"), name)
	if token != "" {
		current, err := store.DashboardSession(r.Context(), token, h.now().UnixMilli())
		if err != nil {
			h.logger.Error("dashboard session lookup failed")
			apihttp.DashboardJSON(w, http.StatusInternalServerError, errorBody{"The account service is unavailable. Try again."})
			return
		}
		if current != nil {
			apihttp.DashboardJSON(w, http.StatusOK, current)
			return
		}
	}
	apihttp.DashboardJSON(w, http.StatusOK, map[string]any{"user": nil})
}

func dashboardCookie(origin string) (string, error) {
	if origin == "" {
		origin = "http://localhost:3000"
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" ||
		parsed.ForceQuery || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", errors.New("invalid dashboard origin")
	}
	switch {
	case parsed.Scheme == "https":
		return "__Host-overline-session", nil
	case parsed.Scheme == "http" && parsed.Hostname() == "localhost":
		return "overline-session", nil
	default:
		return "", errors.New("dashboard origin must use HTTPS or local development")
	}
}

func dashboardSession(cookies, name string) string {
	for part := range strings.SplitSeq(cookies, ";") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(part), name+"="); ok {
			if sessionToken.MatchString(value) {
				return value
			}
			return ""
		}
	}
	return ""
}
