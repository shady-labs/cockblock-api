package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncose"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

var handlePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{2,31}$`)

type account struct {
	ID     string `json:"id,omitempty"`
	Handle string `json:"handle,omitempty"`
	Name   string `json:"name,omitempty"`
}

func (a account) WebAuthnID() []byte                         { return []byte(a.ID) }
func (a account) WebAuthnName() string                       { return a.Handle }
func (a account) WebAuthnDisplayName() string                { return a.Name }
func (a account) WebAuthnCredentials() []webauthn.Credential { return nil }

type storedKey struct {
	ID, UserID string
	PublicKey  []byte
	Counter    int64
}

func passkeyServer(rpID, origin string) (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{Timeout: 2 * time.Minute}
	return webauthn.New(&webauthn.Config{
		RPDisplayName: "down bad", RPID: rpID, RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		AttestationPreference:  protocol.PreferNoAttestation,
		Timeouts:               webauthn.TimeoutsConfig{Registration: timeout, Login: timeout},
	})
}

// Keep a common registration algorithm set for existing browser sessions.
func algorithms() []protocol.CredentialParameter {
	return []protocol.CredentialParameter{
		{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES256},
		{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgES384},
		{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgEdDSA},
		{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgRS256},
		{Type: protocol.PublicKeyCredentialType, Algorithm: webauthncose.AlgMLDSA44},
	}
}

func createInput(data []byte) (account, error) {
	var body object
	_ = json.Unmarshal(data, &body)
	name, _ := body["name"].(string)
	handle, _ := body["handle"].(string)
	name = strings.TrimSpace(name)
	handle = strings.ToLower(strings.TrimSpace(handle))
	if name == "" || len(utf16.Encode([]rune(name))) > 60 {
		return account{}, fail(400, "Enter a workspace name of up to 60 characters.")
	}
	if !handlePattern.MatchString(handle) {
		return account{}, fail(400, "Use 3 to 32 letters, numbers, hyphens, or underscores for your username. Start with a letter.")
	}
	return account{ID: uuid.NewString(), Name: name, Handle: handle}, nil
}

func (h *handler) clientID(r *http.Request) string {
	if h.vercel {
		first, _, _ := strings.Cut(r.Header.Get("X-Vercel-Forwarded-For"), ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip[:min(len(ip), 64)]
		}
	}
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}
	if r.RemoteAddr != "" {
		return r.RemoteAddr
	}
	return "unknown"
}

func (h *handler) issue(w http.ResponseWriter, r *http.Request, data []byte, kind string) error {
	var user account
	var challenge string
	var options any
	if kind == "register" {
		input, err := createInput(data)
		if err != nil {
			return err
		}
		if err = available(r.Context(), h.pool, input.Handle); err != nil {
			return err
		}
		user = input
		creation, session, err := h.web.BeginRegistration(user,
			webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
			webauthn.WithCredentialParameters(algorithms()),
			webauthn.WithExtensions(webauthn.WithExtensionCredProps()))
		if err != nil {
			return err
		}
		challenge, options = session.Challenge, creation.Response
	} else {
		login, session, err := h.web.BeginDiscoverableLogin()
		if err != nil {
			return err
		}
		challenge, options = session.Challenge, login.Response
	}
	return h.issueChallenge(w, r, kind, challenge, options, user)
}
func (h *handler) issueChallenge(w http.ResponseWriter, r *http.Request, kind, challenge string, options, user any) error {
	ctx := r.Context()
	payload, err := json.Marshal(user)
	if err != nil {
		return err
	}
	token := opaque()
	prior := cookie(r, h.challengeName)
	client := digest(h.clientID(r))
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx, "app_challenge_gate"); err != nil {
			return err
		}
		now := time.Now()
		if _, err := tx.Exec(ctx, `DELETE FROM overline.app_challenges WHERE expires<=$1 OR token_hash=$2`, now.UnixMilli(), digest(prior)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM overline.app_sessions WHERE expires<=$1`, now.UnixMilli()); err != nil {
			return err
		}
		var total, perClient int
		if err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE client_hash=$1) FROM overline.app_challenges`, client).Scan(&total, &perClient); err != nil {
			return err
		}
		if total >= 200 || perClient >= 12 {
			return fail(429, "Too many sign-in attempts. Try again in a few minutes.")
		}
		_, err := tx.Exec(ctx, `INSERT INTO overline.app_challenges(token_hash,kind,challenge,client_hash,context,expires)
   VALUES($1,$2,$3,$4,$5,$6)`, digest(token), kind, challenge, client, string(payload), now.Add(challengeLife).UnixMilli())
		return err
	})
	if err != nil {
		return err
	}
	h.setCookie(w, h.challengeName, token, challengeLife)
	apihttp.DashboardJSON(w, 200, options)
	return nil
}

func (h *handler) verify(w http.ResponseWriter, r *http.Request, data []byte, kind, prior string) error {
	ctx := r.Context()
	var user account
	var challenge string
	// Consume before validation, including failed ceremonies. The browser can retry
	// only by requesting a fresh challenge.
	challengeToken := cookie(r, h.challengeName)
	expired := fail(400, "This passkey request expired. Start again.")
	if challengeToken == "" {
		return expired
	}
	err := h.pool.QueryRow(ctx, `DELETE FROM overline.app_challenges
  WHERE token_hash=$1 AND kind=$2 AND expires>$3 RETURNING challenge,context`,
		digest(challengeToken), kind, time.Now().UnixMilli()).Scan(&challenge, &user)
	if errors.Is(err, pgx.ErrNoRows) {
		return expired
	}
	if err != nil {
		return err
	}
	token := opaque()
	status := 200
	if kind == "register" {
		invalid := fail(400, "Passkey registration could not be verified. Start again.")
		parsed, err := protocol.ParseCredentialCreationResponseBytes(data)
		if err != nil || user.ID == "" {
			return invalid
		}
		session := webauthn.SessionData{Challenge: challenge, UserID: user.WebAuthnID(), UserVerification: protocol.VerificationRequired,
			RelyingPartyID: h.web.Config.RPID, CredParams: algorithms(),
			// Reconstruct only the extension requested by issue for primary registration.
			Extensions: protocol.AuthenticationExtensions{CredProps: true}.Session(),
		}
		cred, err := h.web.CreateCredential(user, session, parsed)
		if err != nil || !bytes.Equal(cred.ID, parsed.RawID) || base64.RawURLEncoding.EncodeToString(cred.ID) != parsed.ID {
			return invalid
		}
		if err = h.createAccount(ctx, user, cred, prior, token); err != nil {
			return err
		}
		status = 201
	} else if err = h.authenticate(ctx, data, challenge, prior, token); err != nil {
		return err
	}
	h.setCookie(w, h.sessionName, token, sessionLife)
	h.setCookie(w, h.challengeName, "", 0)
	apihttp.DashboardJSON(w, status, object{"ok": true})
	return nil
}

func (h *handler) authenticate(ctx context.Context, data []byte, challenge, prior, token string) error {
	key, next, err := h.assertAccount(ctx, data, challenge)
	if err != nil {
		return err
	}
	return h.login(ctx, key, next, prior, token)
}

func (h *handler) assertAccount(ctx context.Context, data []byte, challenge string) (storedKey, int64, error) {
	var key storedKey
	var body struct {
		ID string `json:"id"`
	}
	unknown := fail(401, "That passkey is not registered with down bad.")
	if err := json.Unmarshal(data, &body); err != nil || body.ID == "" || len(body.ID) > 1400 {
		return key, 0, unknown
	}
	err := h.pool.QueryRow(ctx, "SELECT id,user_id,public_key,counter FROM overline.app_passkeys WHERE id=$1", body.ID).
		Scan(&key.ID, &key.UserID, &key.PublicKey, &key.Counter)
	if errors.Is(err, pgx.ErrNoRows) {
		return key, 0, unknown
	}
	if err != nil {
		return key, 0, err
	}
	invalid := fail(401, "Passkey sign-in could not be verified. Try again.")
	parsed, err := protocol.ParseCredentialRequestResponseBytes(data)
	if err != nil || base64.RawURLEncoding.EncodeToString(parsed.RawID) != key.ID || !bytes.Equal(parsed.Response.UserHandle, []byte(key.UserID)) {
		return key, 0, invalid
	}
	// Existing records store the COSE key and counter, without the historical backup flags.
	// Use the library's protocol verifier for this record format. Require user
	// verification and presence, check the owner above, then enforce replay limits.
	c := h.web.Config
	if !verifyAssertion(c, parsed, challenge, key.PublicKey) {
		return key, 0, invalid
	}
	auth := parsed.Response.AuthenticatorData
	if auth.Flags.HasBackupState() && !auth.Flags.HasBackupEligible() {
		return key, 0, invalid
	}
	next := int64(auth.Counter)
	if (next > 0 || key.Counter > 0) && next <= key.Counter {
		return key, 0, invalid
	}
	return key, next, nil
}
