package features

import (
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/network"
)

var (
	simplePath    = regexp.MustCompile("^[A-Za-z0-9/._~-]*$")
	dnsPart       = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	secretPath    = regexp.MustCompile("(?i)(ova_|ovi_|dba_|ovl_|gh[pousr]_|github_pat_|sk-|eyJ[a-z0-9]{8}|[a-z0-9_-]{40,})")
	invalidTarget = bad("Choose a public HTTP(S) URL or TCP host:port without credentials, private addresses, query, fragment or secrets.")
)

type coverageTarget struct{ kind, target, name string }

// No endpoint supplied by an installer is contacted until explicitly reviewed.
// Restrict this short-lived request to a narrower format than the monitor editor.
func parseCoverageTarget(raw string) (coverageTarget, error) {
	var v coverageTarget
	if len(raw) < 3 || len(raw) > 300 || strings.ContainsAny(raw, "@?#%\\") {
		return v, invalidTarget
	}
	var host, port string
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || !simplePath.MatchString(u.Path) || secretPath.MatchString(u.Path) {
			return v, invalidTarget
		}
		target, err := network.Endpoint(raw)
		if err != nil || !(target == raw || (u.Path == "" && target == raw+"/")) {
			return v, invalidTarget
		}
		host, port = u.Hostname(), u.Port()
		v = coverageTarget{"http", target, u.Host}
	} else {
		if _, err := network.TCP(raw); err != nil {
			return v, invalidTarget
		}
		var err error
		host, port, err = net.SplitHostPort(raw)
		if err != nil {
			return v, invalidTarget
		}
		v = coverageTarget{"tcp", raw, raw}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return v, invalidTarget
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.String() != host {
			return v, invalidTarget
		}
	} else {
		parts := strings.Split(host, ".")
		if len(parts) < 2 || len(host) > 253 {
			return v, invalidTarget
		}
		for _, part := range parts {
			if !dnsPart.MatchString(part) {
				return v, invalidTarget
			}
		}
		suffix := parts[len(parts)-1]
		if suffix[0] < 'a' || len(suffix) < 2 {
			return v, invalidTarget
		}
		switch suffix {
		case "localhost", "local", "internal", "home", "lan", "localdomain", "arpa", "onion":
			return v, invalidTarget
		}
	}
	if len(v.name) > 80 {
		v.name = v.name[:80]
	}
	return v, nil
}

func ValidCoverageTarget(raw string) bool { _, err := parseCoverageTarget(raw); return err == nil }

func (v coverageTarget) matches(kind, target string) bool {
	if kind != v.kind {
		return false
	}
	target = strings.TrimSpace(target)
	if kind == "http" {
		canonical, err := network.Endpoint(target)
		return err == nil && canonical == v.target
	}
	return strings.ToLower(target) == v.target
}

// SameCoverageTarget prevents later edits and re-linking the same IDs from
// substituting another endpoint's observations in a pending setup window.
func SameCoverageTarget(approved, kind, current string) bool {
	v, err := parseCoverageTarget(approved)
	return err == nil && v.matches(kind, current)
}
