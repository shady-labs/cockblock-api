package identity

import (
	"bytes"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

// Backup ceremonies never create or rotate sessions and are distinct from login
// and signup. Recheck the original session inside the final write transaction.
func (h *handler) backup(w http.ResponseWriter, r *http.Request, token, step string, data []byte) error {
	ctx := r.Context()
	if token == "" {
		return signedOut
	}
	var user account
	session := digest(token)
	err := h.pool.QueryRow(ctx, `SELECT u.id,u.handle,u.name FROM overline.app_sessions s JOIN overline.app_users u ON u.id=s.user_id
 WHERE NOT u.suspended AND s.token_hash=$1 AND s.expires>$2`, session, time.Now().UnixMilli()).Scan(&user.ID, &user.Handle, &user.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return signedOut
	}
	if err != nil {
		return err
	}
	binding := object{"session": session, "user": user.ID}
	if step == "options" {
		opts, sd, err := h.web.BeginDiscoverableLogin()
		if err != nil {
			return err
		}
		return h.issueChallenge(w, r, "backup_proof", sd.Challenge, opts.Response, binding)
	}
	rows, err := h.pool.Query(ctx, `SELECT p.id,coalesce(p.created,u.created) FROM overline.app_passkeys p JOIN overline.app_users u ON u.id=p.user_id WHERE p.user_id=$1 ORDER BY 2`, user.ID)
	if err != nil {
		return err
	}
	var exclude []protocol.CredentialDescriptor
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (object, error) {
		var id string
		var at int64
		if e := row.Scan(&id, &at); e != nil {
			return nil, e
		}
		raw, e := base64.RawURLEncoding.DecodeString(id)
		exclude = append(exclude, protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: raw})
		return object{"createdAt": at}, e
	})
	if err != nil {
		return err
	}
	if step == "list" {
		apihttp.DashboardJSON(w, 200, object{"passkeys": keys})
		return nil
	}
	kind := "backup_proof"
	if step == "verify" {
		kind = "backup_create"
	}
	var challenge string
	err = h.pool.QueryRow(ctx, `DELETE FROM overline.app_challenges WHERE token_hash=$1 AND kind=$2 AND expires>$3 AND context->>'session'=$4 AND context->>'user'=$5 RETURNING challenge`, digest(cookie(r, h.challengeName)), kind, time.Now().UnixMilli(), session, user.ID).Scan(&challenge)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(400, "This backup request expired. Start again.")
	}
	if err != nil {
		return err
	}
	if step == "register" {
		key, next, err := h.assertAccount(ctx, data, challenge)
		if err != nil {
			return err
		}
		if key.UserID != user.ID {
			return fail(403, "Use a passkey for this account.")
		}
		tag, err := h.pool.Exec(ctx, "UPDATE overline.app_passkeys SET counter=$1 WHERE id=$2 AND user_id=$3 AND counter=$4", next, key.ID, user.ID, key.Counter)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fail(409, "Passkey changed. Start again.")
		}
		opts, sd, err := h.web.BeginRegistration(user, webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), webauthn.WithCredentialParameters(algorithms()), webauthn.WithExclusions(exclude))
		if err != nil {
			return err
		}
		return h.issueChallenge(w, r, "backup_create", sd.Challenge, opts.Response, binding)
	}
	invalid := fail(400, "Backup passkey could not be verified. Start again.")
	parsed, err := protocol.ParseCredentialCreationResponseBytes(data)
	if err != nil {
		return invalid
	}
	sd := webauthn.SessionData{Challenge: challenge, UserID: user.WebAuthnID(), UserVerification: protocol.VerificationRequired, RelyingPartyID: h.web.Config.RPID, CredParams: algorithms()}
	cred, err := h.web.CreateCredential(user, sd, parsed)
	if err != nil || !bytes.Equal(cred.ID, parsed.RawID) || base64.RawURLEncoding.EncodeToString(cred.ID) != parsed.ID {
		return invalid
	}
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		var id string
		e := tx.QueryRow(ctx, `SELECT u.id FROM overline.app_users u JOIN overline.app_sessions s ON s.user_id=u.id WHERE u.id=$1 AND NOT u.suspended AND s.token_hash=$2 AND s.expires>$3 FOR UPDATE OF u,s`, user.ID, session, time.Now().UnixMilli()).Scan(&id)
		if errors.Is(e, pgx.ErrNoRows) {
			return signedOut
		}
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `INSERT INTO overline.app_passkeys(id,user_id,public_key,counter,created)
 SELECT $1,$2,$3,$4,$5 WHERE (SELECT count(*) FROM overline.app_passkeys WHERE user_id=$2)<8 ON CONFLICT DO NOTHING`, parsed.ID, user.ID, cred.PublicKey, int64(cred.Authenticator.SignCount), time.Now().UnixMilli())
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return fail(409, "Already registered or eight passkeys saved.")
		}
		_, e = tx.Exec(ctx, `INSERT INTO overline.admin_audit(id,actor,action,target,detail,created) VALUES($1,$2,'add passkey',$2,'Backup credential added',$3)`, uuid.NewString(), user.ID, time.Now().UnixMilli())
		return e
	})
	if err != nil {
		return err
	}
	h.setCookie(w, h.challengeName, "", 0)
	apihttp.DashboardJSON(w, 200, object{"ok": true})
	return nil
}
