package identity

import (
	"bytes"
	"crypto/sha256"

	"github.com/cloudflare/circl/sign/mldsa/mldsa44"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"
)

// Select only by the stored credential. Never retry a failed assertion with
// another algorithm. Both paths require same-origin verification, UP and UV.
func verifyAssertion(c *webauthn.Config, p *protocol.ParsedCredentialAssertionData, challenge string, stored []byte) bool {
	var info webauthncose.PublicKeyData
	if err := webauthncbor.Unmarshal(stored, &info); err != nil {
		return false
	}
	if info.Algorithm != int64(webauthncose.AlgMLDSA44) {
		return p.Verify(challenge, c.RPID, "", c.RPOrigins, c.RPTopOrigins, c.RPTopOriginVerificationMode, false, true, true, stored) == nil
	}
	// Node 24 may have registered ML-DSA-44. go-webauthn v0.17 knows the
	// COSE identifier but lacks the AKP signature verifier. Keep its WebAuthn
	// ceremony checks and use CIRCL for this signature type only.
	if info.KeyType != int64(webauthncose.AKP) {
		return false
	}
	var akp struct {
		Public []byte `cbor:"-1,keyasint"`
	}
	var key mldsa44.PublicKey
	if webauthncbor.Unmarshal(stored, &akp) != nil || key.UnmarshalBinary(akp.Public) != nil {
		return false
	}
	if p.Response.CollectedClientData.Verify(challenge, protocol.AssertCeremony, c.RPOrigins, c.RPTopOrigins, c.RPTopOriginVerificationMode, false) != nil {
		return false
	}
	rpHash := sha256.Sum256([]byte(c.RPID))
	if p.Response.AuthenticatorData.Verify(rpHash[:], nil, true, true) != nil {
		return false
	}
	raw := p.Raw.AssertionResponse
	clientHash := sha256.Sum256(raw.ClientDataJSON)
	signed := append(bytes.Clone(raw.AuthenticatorData), clientHash[:]...)
	return mldsa44.Verify(&key, signed, nil, p.Response.Signature)
}
