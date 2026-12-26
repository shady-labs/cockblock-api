package regional

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/network"
)

func TestSignedProbe(t *testing.T) {
	for _, region := range []string{"bom1", "sin1"} {
		key := rand.Text() + rand.Text()
		server := httptest.NewTLSServer(Handler(region, key))
		defer server.Close()
		p := peer{server.URL + path, key}
		j := job{rand.Text(), region, "http://127.0.0.1", time.Now().UnixMilli(), 2, 500}
		gap := func(p peer, j job) {
			t.Helper()
			if r := p.send(t.Context(), server.Client(), j); r.State != "" {
				t.Fatal("invalid result accepted")
			}
		}
		gap(p, j)
		j.Target = "https://example.org"
		gap(peer{p.url, "wrong"}, j)
		j.Issued -= 10000
		gap(p, j)
		j.Issued += 10000
		j.Region = "iad1"
		gap(p, j)
		j.Region = region
		// A synthetic target response goes through the real signed transport.
		s := httptest.NewTLSServer(handler(region, key, func(_ *http.Request, j job) network.Result {
			return network.Result{State: "degraded", Code: 200, Duration: new(500), Latency: new(500)}
		}))
		defer s.Close()
		p.url = s.URL + path
		if r := p.send(t.Context(), s.Client(), j); r.Region != region || r.State != "degraded" || r.Detail != "HTTP 200" {
			t.Fatal(r)
		}
		if r := p.send(t.Context(), s.Client(), j); r.State != "" {
			t.Fatal("replay")
		}
		s.Close()
		if r := p.send(t.Context(), s.Client(), j); r.State != "" {
			t.Fatal("disconnect")
		}
	}
}
