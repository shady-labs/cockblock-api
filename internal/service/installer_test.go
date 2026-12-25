package service

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Pin the separately distributed trust root. Never derive it from the assets.
func TestLinuxInstallerCompatibility(t *testing.T) {
	const version = "v1.3.1"
	const expected = "94cdcda086ec83164faae9fe6726564797f75f02d39b7990ab6562db7a15083b"
	const public = "NGtk7y4nPrziWr48Qk5ur/PPiY+gLv2p1xixeSMsLLs="
	key, err := base64.StdEncoding.DecodeString(public)
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatal("invalid installer trust root")
	}
	manifest, err := os.ReadFile("agentrelease/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile("agentrelease/SHA256SUMS.sig")
	if err != nil {
		t.Fatal(err)
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil || !ed25519.Verify(key, append([]byte("downbad-agent\n"+version+"\n"), manifest...), signature) {
		t.Fatal("invalid release manifest signature")
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(linuxInstaller))); got != expected {
		t.Fatalf("Linux installer changed, SHA-256 %s", got)
	}
	matches := 0
	for _, line := range strings.Split(string(manifest), "\n") {
		if strings.HasSuffix(line, "  install.sh") {
			matches++
			if line != expected+"  install.sh" {
				t.Fatal("release digest mismatch")
			}
		}
	}
	if matches != 1 {
		t.Fatalf("expected one signed install.sh, found %d", matches)
	}
}
