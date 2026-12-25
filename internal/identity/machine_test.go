package identity

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestDesktopApproval(t *testing.T) {
	proof := strings.Repeat("A", 43)
	sum := sha256.Sum256([]byte(proof))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	for _, port := range []int{1024, 65535} {
		if !validDesktop(&port, challenge) || validDesktop(&port, "") || validDesktop(&port, strings.Repeat("B", 43)) {
			t.Fatal("desktop challenge shape")
		}
	}
	id, code := "fixture", "0123ABCD"
	hash := digest(id + code)
	if !validConsent(id, hash, challenge, "", proof) || !validConsent(id, hash, challenge, "0123abcd", "") {
		t.Fatal("expected local proof and manual fallback to work independently")
	}
	if validConsent(id, hash, challenge, "", strings.Repeat("C", 42)+"A") || validConsent(id, hash, "", "", proof) || validConsent(id, hash, challenge, code, proof) || validConsent("other", hash, challenge, code, "") {
		t.Fatal("wrong proof, unsupported client, mixed proof or wrong request accepted")
	}
}
