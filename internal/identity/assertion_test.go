package identity

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/protocol"
)

// Credentials created before the verifier upgrade store an AKP COSE key with
// integer labels. Keep the fixture independent of the library's current types.
func TestStoredMLDSA44Assertion(t *testing.T) {
	const rp, origin = "browser.example", "https://browser.example"
	server, err := passkeyServer(rp, origin)
	if err != nil {
		t.Fatal(err)
	}
	key, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}
	stored, err := cbor.Marshal(map[int]any{1: 7, 3: -48, -1: key.Public().(*mldsa.PublicKey).Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	challenge := encode([]byte("synthetic passkey challenge"))
	for _, tc := range []struct {
		name, domain, clientOrigin string
		flags                      byte
		crossOrigin, accept        bool
	}{
		{"stored credential", rp, origin, 5, false, true},
		{"presence required", rp, origin, 4, false, false},
		{"verification required", rp, origin, 1, false, false},
		{"different relying party", "other.example", origin, 5, false, false},
		{"different origin", rp, "https://other.example", 5, false, false},
		{"cross origin", rp, origin, 5, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := json.Marshal(object{"type": "webauthn.get", "origin": tc.clientOrigin, "challenge": challenge, "crossOrigin": tc.crossOrigin})
			if err != nil {
				t.Fatal(err)
			}
			rpHash := sha256.Sum256([]byte(tc.domain))
			auth := append(rpHash[:], tc.flags, 0, 0, 0, 1)
			clientHash := sha256.Sum256(client)
			sig, err := key.Sign(rand.Reader, append(auth, clientHash[:]...), nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(object{"type": "public-key", "id": "aWQ", "rawId": "aWQ", "response": object{
				"clientDataJSON": encode(client), "authenticatorData": encode(auth), "signature": encode(sig), "userHandle": "dXNlcg",
			}})
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
			if err != nil {
				t.Fatal(err)
			}
			if got := verifyAssertion(server.Config, parsed, challenge, stored); got != tc.accept {
				t.Fatalf("verified %v, want %v", got, tc.accept)
			}
			if tc.accept {
				if verifyAssertion(server.Config, parsed, "different", stored) {
					t.Fatal("accepted another challenge")
				}
				parsed.Response.Signature[0] ^= 1
				if verifyAssertion(server.Config, parsed, challenge, stored) {
					t.Fatal("accepted an invalid signature")
				}
			}
		})
	}
}
