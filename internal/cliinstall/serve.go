// Package cliinstall serves the installers for one reviewed release.
package cliinstall

import (
	_ "embed"
	"net/http"
	"strings"
	"time"
)

//go:embed SERVED_VERSION
var version string

//go:embed install.sh
var shell string

//go:embed install.ps1
var powershell string

var releaseClient = &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func Serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	tag := strings.TrimSpace(version)
	script := shell
	if r.URL.Path == "/cli/install.ps1" {
		script = powershell
	}
	if r.Method == "HEAD" {
		req, err := http.NewRequestWithContext(r.Context(), "HEAD", "https://github.com/shady-labs/downbad-infra/releases/download/cli-"+tag+"/provenance.jsonl", nil)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		resp, err := releaseClient.Do(req)
		if err != nil {
			w.WriteHeader(503)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 302 && resp.StatusCode != 200 {
			w.WriteHeader(503)
		}
		return
	}
	w.Write([]byte(strings.ReplaceAll(script, "@VERSION@", tag)))
}
