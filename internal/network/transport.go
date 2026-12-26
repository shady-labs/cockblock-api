// Package network applies the hosted monitor egress policy to probes and deliveries.
package network

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/shady-labs/cockblock-api/internal/outbox"
)

var restricted = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}
var internet6 = netip.MustParsePrefix("2000::/3")
var errRestricted = errors.New("The destination resolved to a restricted address.")
var errPrivateIP = errors.New("The destination must use a public IP address.")

func publicAddress(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Zone() != "" || (addr.Is6() && !internet6.Contains(addr)) {
		return false
	}
	for _, block := range restricted {
		if block.Contains(addr) {
			return false
		}
	}
	return true
}

type transport struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
}

var public = transport{net.DefaultResolver.LookupNetIP, (&net.Dialer{}).DialContext}

// Reject a mixed public/private answer in its entirety. Never let a subsequent
// DNS lookup choose a different address, or a proxy bypass the check.
func (t transport) dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{literal}
	} else {
		ips, err = t.lookup(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		// LookupNetIP may represent DNS A records as IPv4-mapped addresses.
		// Always validate and dial the unwrapped IPv4 value in that case.
		for i, ip := range ips {
			ips[i] = ip.Unmap()
		}
	}
	if len(ips) == 0 {
		return nil, errRestricted
	}
	for _, ip := range ips {
		if !publicAddress(ip) {
			return nil, errRestricted
		}
	}
	return t.dial(ctx, "tcp", net.JoinHostPort(ips[0].String(), port))
}

// RoundTrip intentionally does not follow redirects. Each HTTP request retains
// its original Host and TLS name, but dials exactly one validated address.
func (t transport) request(ctx context.Context, value string, delivery *outbox.Delivery) (int, error) {
	canonical, err := Endpoint(value)
	if err != nil {
		return 0, err
	}
	method := "GET"
	var body string
	if delivery != nil {
		method = "POST"
		body = delivery.Payload
	}
	req, err := http.NewRequestWithContext(ctx, method, canonical, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "")
	if delivery != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Overline-Delivery", delivery.ID)
	}
	client := &http.Transport{DialContext: t.dialPublic, DisableKeepAlives: true, DisableCompression: true}
	res, err := client.RoundTrip(req)
	if err != nil {
		return 0, err
	}
	res.Body.Close()
	return res.StatusCode, nil
}

// Never surface a webhook URL, credentials, resolved address or query string in
// dashboard-facing failures. Preserve the existing transport codes.
func failure(ctx context.Context, err error, action string) string {
	var dns *net.DNSError
	var nerr net.Error
	var hostname x509.HostnameError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()):
		return action + " timed out"
	case errors.Is(err, errRestricted):
		return errRestricted.Error()
	case errors.Is(err, errPrivateIP):
		return errPrivateIP.Error()
	case errors.Is(err, syscall.ECONNREFUSED):
		return "ECONNREFUSED"
	case errors.Is(err, syscall.ECONNRESET):
		return "ECONNRESET"
	case errors.Is(err, syscall.ENETUNREACH):
		return "ENETUNREACH"
	case errors.Is(err, syscall.EHOSTUNREACH):
		return "EHOSTUNREACH"
	case errors.As(err, &hostname):
		return "ERR_TLS_CERT_ALTNAME_INVALID"
	case errors.As(err, &authority):
		if authority.Cert != nil && authority.Cert.CheckSignatureFrom(authority.Cert) == nil {
			return "DEPTH_ZERO_SELF_SIGNED_CERT"
		}
		return "UNABLE_TO_VERIFY_LEAF_SIGNATURE"
	case errors.As(err, &invalid):
		if invalid.Reason == x509.Expired && invalid.Cert != nil {
			if time.Now().Before(invalid.Cert.NotBefore) {
				return "CERT_NOT_YET_VALID"
			}
			return "CERT_HAS_EXPIRED"
		}
		return "CERT_REJECTED"
	case errors.As(err, &dns):
		if dns.IsNotFound {
			return "ENOTFOUND"
		}
		return "EAI_AGAIN"
	}
	return action + " failed"
}

type Result struct {
	Region   string
	Code     int
	Duration *int
	State    string
	Latency  *int
	Detail   string
}

func Probe(ctx context.Context, kind, target string, timeout time.Duration, slow int) Result {
	return public.probe(ctx, kind, target, timeout, slow)
}

func (t transport) probe(ctx context.Context, kind, target string, timeout time.Duration, slow int) Result {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var err error
	var code int
	detail := "TCP connection accepted"
	if kind == "tcp" {
		if _, err = TCP(target); err == nil {
			var conn net.Conn
			conn, err = t.dialPublic(ctx, "tcp", target)
			if err == nil {
				conn.Close()
			}
		}
	} else {
		code, err = t.request(ctx, target, nil)
		detail = "HTTP " + strconv.Itoa(code)
		if err == nil && (code < 200 || code >= 300) {
			return Result{State: "down", Code: code, Duration: new(int(time.Since(start).Round(time.Millisecond).Milliseconds())), Detail: detail}
		}
	}
	if err != nil {
		return Result{State: "down", Duration: new(int(time.Since(start).Round(time.Millisecond).Milliseconds())), Detail: failure(ctx, err, "Check")}
	}
	ms := int(time.Since(start).Round(time.Millisecond).Milliseconds())
	state := "operational"
	if slow > 0 && ms >= slow {
		state = "degraded"
	}
	return Result{State: state, Code: code, Duration: &ms, Latency: &ms, Detail: detail}
}

func Send(ctx context.Context, item outbox.Delivery) outbox.Result {
	return public.send(ctx, item)
}

func (t transport) send(ctx context.Context, item outbox.Delivery) outbox.Result {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	status, err := t.request(ctx, item.URL, &item)
	if err != nil {
		return outbox.Result{Detail: failure(ctx, err, "Delivery")}
	}
	return outbox.Result{OK: status >= 200 && status < 300, Detail: fmt.Sprintf("HTTP %d", status)}
}
