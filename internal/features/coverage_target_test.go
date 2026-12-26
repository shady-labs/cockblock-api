package features

import "testing"

func TestCoverageTargets(t *testing.T) {
	for _, v := range []string{"https://example.org", "http://api.example.org:8080/health", "example.org:443", "8.8.8.8:80", "[2606:4700:4700::1111]:443"} {
		if !ValidCoverageTarget(v) {
			t.Errorf("unexpected rejection of %s", v)
		}
	}
	for _, v := range []string{"http://localhost", "machine:80", "https://169.254.169.254/", "127.0.0.1:22", "http://10.0.0.2", "http://127.1", "http://192.168.1.1:80/", "http://2130706433", "https://api.internal", "https://name:pass@example.org/", "https://example.org/#", "https://example.org/?q", "https://example.org/%ab", "https://example.org/../a", "http://example.org:0", "http://example.org/ova_fixture", "https://example.org/ab c", "https://example.org/\n", "http://example.org/.", "http://example.org@internal.com:80", "[::1]:81", "example.org:0008"} {
		if ValidCoverageTarget(v) {
			t.Errorf("accepted invalid input %q", v)
		}
	}
}
