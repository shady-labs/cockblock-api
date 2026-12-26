package identity

import (
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// On Go 1.27, go-webauthn verifies every supported stored COSE key, including
// ML-DSA-44. Require a browser origin, user verification and user presence.
// Do not accept opaque origins, cross-origin ceremonies or AppID fallback.
func verifyAssertion(c *webauthn.Config, p *protocol.ParsedCredentialAssertionData, challenge string, stored []byte) bool {
	return p.Verify(challenge, c.RPID, "", c.RPOrigins, nil, c.RPTopOrigins,
		c.RPTopOriginVerificationMode, false, true, true, stored, c.Signature) == nil
}
