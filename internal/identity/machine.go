package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

func validDesktop(port *int, challenge string) bool {
	if port == nil {
		return challenge == ""
	}
	if *port < 1024 || *port > 65535 || !validToken.MatchString(challenge) {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(challenge)
	return err == nil
}

// Only a digest travels at start. The private verifier used for polling never
// goes to the browser. A code remains usable if local browser access is blocked.
func validConsent(id, expectedCode, challenge, code, proof string) bool {
	if proof == "" {
		return subtle.ConstantTimeCompare([]byte(expectedCode), []byte(digest(id+strings.ToUpper(strings.TrimSpace(code))))) == 1
	}
	if code != "" || challenge == "" || !validToken.MatchString(proof) {
		return false
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(proof); err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(proof))
	return subtle.ConstantTimeCompare([]byte(challenge), []byte(base64.RawURLEncoding.EncodeToString(sum[:]))) == 1
}

type machineStatus struct {
	desktop, claimed, reported bool
	progress                   string
}

func (m machineStatus) stage() string {
	switch {
	case m.progress == "failed":
		return "failed"
	case m.reported && (!m.desktop || m.progress == "running"):
		return "reported"
	case m.progress == "running":
		return "running"
	case m.claimed:
		return "claimed"
	default:
		return "installing"
	}
}

// The device row is locked by Device. Claim replaces the ticket digest
// atomically. The reporting token is never returned to this package.
func pollMachine(ctx context.Context, tx pgx.Tx, in deviceInput, slug, server string) (object, error) {
	var m machineStatus
	err := tx.QueryRow(ctx, `SELECT d.callback_port IS NOT NULL, d.ticket_hash IS NOT NULL AND s.token_hash<>d.ticket_hash,
 jsonb_array_length(s.history)>0, COALESCE(d.machine_progress,'')
 FROM overline.device_requests d JOIN overline.servers s ON s.id=d.server_id AND s.workspace=d.workspace
 WHERE d.id=$1 AND d.workspace=$2 AND d.server_id=$3`, in.ID, slug, server).Scan(&m.desktop, &m.claimed, &m.reported, &m.progress)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	if in.Progress != "" && m.stage() != "reported" && m.progress != "failed" && m.progress != in.Progress {
		if in.Progress == "running" && !m.claimed {
			return nil, fail(409, "Wait for the agent claim.")
		}
		if _, err := tx.Exec(ctx, "UPDATE overline.device_requests SET machine_progress=$2 WHERE id=$1", in.ID, in.Progress); err != nil {
			return nil, err
		}
		m.progress = in.Progress
	}
	switch m.stage() {
	case "reported", "failed":
		if m.stage() == "reported" {
			return object{"state": "reported", "enrollmentState": "active"}, nil
		}
		return object{"state": "failed", "enrollmentState": "failed"}, nil
	default:
		state := "unclaimed"
		if m.claimed {
			state = "claimed"
		}
		return object{"state": "waiting", "enrollmentState": state}, nil
	}
}

// Only the signed-in issuer can follow an approved machine in its original
// workspace. Never make the public request ID a status credential.
func (h *handler) machineProgress(ctx context.Context, id, slug, user string, now int64) (object, error) {
	var name, platform string
	var server *string
	var expires int64
	var scopes []string
	var removed bool
	var m machineStatus
	err := h.pool.QueryRow(ctx, `SELECT d.machine_name,d.platform,d.scopes,d.expires,d.server_id,s.id IS NULL,
 d.callback_port IS NOT NULL, COALESCE(s.token_hash<>d.ticket_hash,false), COALESCE(jsonb_array_length(s.history)>0,false),
 COALESCE(d.machine_progress,'') FROM overline.device_requests d
 LEFT JOIN overline.servers s ON s.id=d.server_id AND s.workspace=d.workspace
 WHERE d.id=$1 AND d.workspace=$2 AND d.issuer=$3 AND d.expires>$4 AND d.client='machine' AND d.state='approve'`, id, slug, user, now).Scan(&name, &platform, &scopes, &expires, &server, &removed, &m.desktop, &m.claimed, &m.reported, &m.progress)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && server != nil && removed {
		return nil, fail(410, "Request expired or unavailable.")
	}
	if err != nil {
		return nil, err
	}
	out := object{"id": id, "name": name, "platform": platform, "scopes": scopes, "expires": expires, "workspace": slug, "environment": h.origin, "client": "machine", "stage": m.stage()}
	if server != nil {
		out["serverId"] = *server
	} else if m.progress != "failed" {
		out["stage"] = "approved"
	}
	switch {
	case m.progress == "failed":
		out["enrollmentState"] = "failed"
	case server == nil:
		out["enrollmentState"] = "pending"
	case m.reported:
		out["enrollmentState"] = "active"
	case m.claimed:
		out["enrollmentState"] = "claimed"
	default:
		out["enrollmentState"] = "unclaimed"
	}
	return out, nil
}
