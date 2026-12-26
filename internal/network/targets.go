package network

import (
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"
)

// Endpoint canonicalizes before validating IPs so alternate IPv4 spellings,
// Unicode domains, escapes and dot segments follow the WHATWG URL rules.
func Endpoint(value string) (string, error) {
	target, err := whatwg.Parse(value)
	if err != nil {
		return "", errors.New("Invalid URL")
	}
	if (target.Scheme() != "http" && target.Scheme() != "https") || target.Username() != "" || target.Password() != "" || target.Hash() != "" {
		return "", errors.New("Use an HTTP or HTTPS URL without credentials or a fragment.")
	}
	host := strings.Trim(target.Hostname(), "[]")
	if host == "" {
		return "", errors.New("Invalid URL")
	}
	if addr, err := netip.ParseAddr(host); err == nil && !publicAddress(addr) {
		return "", errPrivateIP
	}
	return target.Href(false), nil
}

var tcpPattern = regexp.MustCompile("(?i)^(\\[[0-9a-f:]+\\]|[a-z0-9.-]+):([0-9]+)$")

func TCP(value string) (string, error) {
	invalid := errors.New("Use a host:port or [IPv6]:port TCP address.")
	parts := tcpPattern.FindStringSubmatch(value)
	if parts == nil {
		return "", invalid
	}
	port, err := strconv.ParseUint(parts[2], 10, 16)
	if err != nil || port == 0 {
		return "", invalid
	}
	host := strings.Trim(parts[1], "[]")
	addr, err := netip.ParseAddr(host)
	if err == nil && !publicAddress(addr) {
		return "", errPrivateIP
	}
	if err != nil && strings.Contains(host, ":") {
		return "", errors.New("Invalid IPv6 address.")
	}
	return value, nil
}
