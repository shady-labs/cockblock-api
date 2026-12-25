package cliinstall

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Candidate builds may not be published yet. HEAD and both installers must use
// the same reviewed pin until an explicit release promotion changes it.
func TestServedVersion(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile(name)
		tag := strings.TrimSpace(string(raw))
		if err != nil || !regexp.MustCompile(`^v[0-9]+[.][0-9]+[.][0-9]+$`).MatchString(tag) {
			t.Fatalf("invalid %s", name)
		}
		return tag
	}
	expected := read("SERVED_VERSION")
	read("VERSION")
	original := releaseClient.Transport
	t.Cleanup(func() { releaseClient.Transport = original })
	status := http.StatusFound
	calls := 0
	releaseClient.Transport = releaseTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "HEAD" || r.URL.String() != "https://github.com/shady-labs/downbad-infra/releases/download/cli-"+expected+"/provenance.jsonl" {
			t.Fatal("availability check did not use installer pin")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})
	for _, path := range []string{"/cli/install.sh", "/cli/install.ps1"} {
		response := httptest.NewRecorder()
		Serve(response, httptest.NewRequest("GET", path, nil))
		if response.Code != 200 || !strings.Contains(response.Body.String(), "'"+expected+"'") || strings.Contains(response.Body.String(), "@VERSION@") {
			t.Fatal("installer did not use reviewed version", path)
		}
		for code, want := range map[int]int{200: 200, 302: 200, 404: 503} {
			status = code
			w := httptest.NewRecorder()
			Serve(w, httptest.NewRequest("HEAD", path, nil))
			if w.Code != want || w.Body.Len() != 0 {
				t.Fatalf("HEAD status %d on %s", w.Code, path)
			}
		}
	}
	if calls != 6 {
		t.Fatalf("unexpected metadata requests %d", calls)
	}
}
