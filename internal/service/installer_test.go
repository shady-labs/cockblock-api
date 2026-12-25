package service

import (
	"crypto/sha256"
	"fmt"
	"testing"

	installer "github.com/shady-labs/downbad-agent"
)

// Review the rendered shell script and exercise enrollment before changing this pin.
func TestLinuxInstallerCompatibility(t *testing.T) {
	script, err := installer.Linux()
	if err != nil {
		t.Fatal(err)
	}
	const expected = "47080dd9f1cfd1b97fee72dd97ea036149fdd96ff4c5de7e2b1025ada0c92264"
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(script))); got != expected {
		t.Fatalf("Linux installer changed, SHA-256 %s", got)
	}
}
