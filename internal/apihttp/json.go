// Package apihttp writes responses with the deployed API's HTTP headers.
package apihttp

import (
	"encoding/json"
	"net/http"
)

const publicPolicy = "default-src 'none'; img-src 'self'; script-src 'self'; style-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
const privatePolicy = "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; object-src 'none'"

func JSON(w http.ResponseWriter, status int, body any) {
	writeJSON(w, status, body, publicPolicy)
}

func DashboardJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("X-Frame-Options", "DENY")
	writeJSON(w, status, body, privatePolicy)
}

func writeJSON(w http.ResponseWriter, status int, body any, policy string) {
	if policy != privatePolicy || status != http.StatusNoContent {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", policy)
	w.WriteHeader(status)
	if status != http.StatusNoContent {
		_ = json.NewEncoder(w).Encode(body)
	}
}

// Text writes installer scripts and opaque agent tokens without JSON encoding.
func Text(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", publicPolicy)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(value))
}
