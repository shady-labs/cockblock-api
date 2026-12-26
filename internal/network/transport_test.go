package network

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/outbox"
)

func TestDestinationPolicy(t *testing.T) {
	for _, addr := range []string{"0.0.0.0", "127.0.0.1", "169.254.169.254", "10.2.0.33", "100.64.0.2", "192.168.5.6", "198.51.100.1", "::1", "::ffff:127.0.0.1", "fe80::1", "fd00::1", "2001:db8::1", "2002:7f00:1::1", "3fff::1"} {
		if publicAddress(netip.MustParseAddr(addr)) {
			t.Error("restricted IP allowed", addr)
		}
		if _, err := Endpoint("https://" + net.JoinHostPort(addr, "443")); err == nil {
			t.Error("restricted endpoint", addr)
		}
		if _, err := TCP(net.JoinHostPort(addr, "5432")); err == nil {
			t.Error("restricted TCP target", addr)
		}
	}
	for _, addr := range []string{"93.184.216.34", "2606:4700::1111"} {
		if !publicAddress(netip.MustParseAddr(addr)) {
			t.Error("public IP rejected", addr)
		}
		if _, err := TCP(net.JoinHostPort(addr, "5432")); err != nil {
			t.Error(err)
		}
	}
	for _, target := range []string{"http://0x7f000001/", "http://127.1/", "http://2130706433/", "http://0177.0.0.1/"} {
		if _, err := Endpoint(target); !errors.Is(err, errPrivateIP) {
			t.Errorf("rejected with wrong error for %s: %v", target, err)
		}
	}
	for _, target := range []string{"https://user:secret@example.org", "http://example.org/#fragment", "file:///etc/hosts", "ftp://example.org", "not a URL"} {
		if _, err := Endpoint(target); err == nil {
			t.Errorf("accepted malformed endpoint %s", target)
		}
	}
	for raw, want := range map[string]string{"HTTPS://Example.COM:443": "https://example.com/", "http://Example.com:80/one/../two three?query=1": "http://example.com/two%20three?query=1", "https://[2606:4700::1111]/": "https://[2606:4700::1111]/"} {
		if got, err := Endpoint(raw); err != nil || got != want {
			t.Errorf("%q => %q %v", raw, got, err)
		}
	}
	for _, target := range []string{"example.org", "localhost:0", "host:65536", "host:port", "[:::]:443", "http://example.org:443"} {
		if _, err := TCP(target); err == nil {
			t.Error("accepted invalid TCP target", target)
		}
	}
}

func TestMixedAnswersAndDNSFailures(t *testing.T) {
	for _, a := range []string{"10.1.1.1", "::ffff:127.0.0.1", "2001:db8::1"} {
		tr := transport{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr(a)}, nil
		},
			dial: func(context.Context, string, string) (net.Conn, error) {
				t.Error("mixed result dialed")
				return nil, errors.New("dialed")
			}}
		for kind, target := range map[string]string{"http": "https://example.invalid/", "tcp": "example.invalid:443"} {
			r := tr.probe(t.Context(), kind, target, time.Second, 0)
			if r.State != "down" || r.Latency != nil || r.Detail != errRestricted.Error() {
				t.Errorf("%s: %+v", kind, r)
			}
		}
	}
	tr := transport{lookup: func(ctx context.Context, _, _ string) ([]netip.Addr, error) { <-ctx.Done(); return nil, ctx.Err() }}
	if r := tr.probe(t.Context(), "tcp", "example.invalid:80", time.Millisecond, 0); r.Detail != "Check timed out" {
		t.Fatal(r)
	}
}

func TestPinnedTLSNameAndErrorRedaction(t *testing.T) {
	names := make(chan string, 1)
	tr := transport{
		lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "93.184.216.34:443" {
				return nil, errors.New("unexpected TLS destination")
			}
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				server.SetDeadline(time.Now().Add(2 * time.Second))
				tlsServer := tls.Server(server, &tls.Config{
					MinVersion: tls.VersionTLS12,
					GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
						names <- hello.ServerName
						return nil, errors.New("intentional handshake failure")
					},
				})
				_ = tlsServer.Handshake()
			}()
			return client, nil
		},
	}
	r := tr.send(t.Context(), outbox.Delivery{ID: "stable", Payload: "{}", URL: "https://example.invalid/secret"})
	if r.OK || strings.Contains(r.Detail, "secret") {
		t.Fatal("TLS fail-open or unredacted error")
	}
	select {
	case name := <-names:
		if name != "example.invalid" {
			t.Fatal(name)
		}
	default:
		t.Fatal("TLS handshake did not carry requested hostname")
	}
	if got := failure(t.Context(), x509.HostnameError{Host: "example.invalid"}, "Check"); got != "ERR_TLS_CERT_ALTNAME_INVALID" {
		t.Fatal(got)
	}
}

func TestPinnedRequestsAndWebhookTransport(t *testing.T) {
	for _, code := range []int{204, 302, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			const dest = "http://example.invalid:8080/path"
			const payload = "{\"event\":\"α\"}"
			requests := make(chan string, 3)
			tr := transport{
				lookup: func(ctx context.Context, network, host string) ([]netip.Addr, error) {
					if host != "example.invalid" {
						return nil, errors.New("unexpected destination")
					}
					return []netip.Addr{netip.MustParseAddr("::ffff:93.184.216.34")}, nil
				},
				dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					if addr != "93.184.216.34:8080" {
						return nil, errors.New("did not pin resolved address")
					}
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						server.SetDeadline(time.Now().Add(time.Second))
						req, err := http.ReadRequest(bufio.NewReader(server))
						if err != nil {
							return
						}
						body, _ := io.ReadAll(req.Body)
						req.Body.Close()
						requests <- strings.Join([]string{req.Method, req.Host, req.URL.Path, req.Header.Get("X-Overline-Delivery"), req.Header.Get("Content-Type"), string(body)}, " ")
						time.Sleep(2 * time.Millisecond)
						fmt.Fprintf(server, "HTTP/1.1 %d Response\r\nLocation: /never-follow\r\nContent-Length: 0\r\n\r\n", code)
					}()
					return client, nil
				},
			}
			check := tr.probe(t.Context(), "http", dest, time.Second, 1)
			delivery := tr.send(t.Context(), outbox.Delivery{ID: "stable-id", URL: dest, Payload: payload})
			detail := fmt.Sprintf("HTTP %d", code)
			if check.Detail != detail || delivery.Detail != detail || delivery.OK != (code == 204) {
				t.Fatalf("check %+v delivery %+v", check, delivery)
			}
			if code == 204 {
				if check.State != "degraded" || check.Latency == nil {
					t.Fatal(check)
				}
			} else if check.State != "down" || check.Latency != nil {
				t.Fatal(check)
			}
			if len(requests) != 2 {
				t.Fatal("unexpected number of requests")
			}
			if got := <-requests; got != "GET example.invalid:8080 /path   " {
				t.Fatal(got)
			}
			if got := <-requests; got != "POST example.invalid:8080 /path stable-id application/json "+payload {
				t.Fatal(got)
			}
		})
	}
}

func TestEndpointCanonicalIdentity(t *testing.T) {
	// Reopening a saved target must preserve its identity and query order.
	const saved = "https://xn--bcher-kva.example/a%2Fb?key=one&key=two"
	for _, input := range []string{saved, "HTTPS://Bücher.Example:443/a%2Fb?key=one&key=two"} {
		if got, err := Endpoint(input); err != nil || got != saved {
			t.Errorf("Endpoint(%q) = %q, %v, want %q", input, got, err, saved)
		}
	}
}
