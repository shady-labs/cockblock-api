package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

type deviceInput struct {
	Client   string `json:"client"`
	Access   string `json:"access"`
	ID       string `json:"id"`
	Verifier string `json:"verifier"`
}

func strictInput(r *http.Request, v any) error {
	data, err := requestBody(r, 2048)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		return fail(400, "Invalid request.")
	}
	return nil
}
func deviceScopes(client, access string) []string {
	scopes := []string{"monitors:read", "incidents:read", "servers:read", "status:read", "alerts:read", "deployments:read"}
	switch {
	case access == "read" && (client == "mcp" || client == "cli"):
		return scopes
	case access == "write" && client == "cli":
		return append(scopes, "monitors:write")
	case access == "propose" && client == "mcp":
		return append(scopes, "changes:propose")
	default:
		return nil
	}
}

// Device is deliberately unauthenticated and accepts no ambient credentials.
// The URL identifies a request. Only its initiating process knows the verifier.
func Device(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	var in deviceInput
	if r.Method != "POST" || len(r.Header.Values("Authorization")) > 0 || len(r.Header.Values("Origin")) > 0 || len(r.Header.Values("Cookie")) > 0 || strictInput(r, &in) != nil {
		apihttp.JSON(w, 400, object{"error": "Expected a CLI request."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var out object
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		if r.URL.Path == "/v1/authorization/start" {
			scopes := deviceScopes(in.Client, in.Access)
			if scopes == nil || in.ID != "" || in.Verifier != "" {
				return fail(400, "Unsupported login.")
			}
			// Serialize the short-lived, global queue to bound unauthenticated storage.
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(45012001)"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "DELETE FROM overline.device_requests WHERE expires<=$1", now); err != nil {
				return err
			}
			var full bool
			if err := tx.QueryRow(ctx, "SELECT count(*)>=512 FROM overline.device_requests").Scan(&full); err != nil {
				return err
			}
			if full {
				return fail(429, "Too many sign-ins. Try again in five minutes.")
			}
			id, verifier := uuid.NewString(), opaque()
			var b [4]byte
			rand.Read(b[:])
			code := fmt.Sprintf("%X", b)
			expires := now + 300000
			_, err := tx.Exec(ctx, `INSERT INTO overline.device_requests(id,client,scopes,verifier_hash,code_hash,expires)
 VALUES($1,$2,$3,$4,$5,$6)`, id, in.Client, scopes, digest(verifier), digest(id+code), expires)
			out = object{"id": id, "verifier": verifier, "code": code, "expires": expires}
			return err
		}
		if uuid.Validate(in.ID) != nil || !validToken.MatchString(in.Verifier) || in.Access != "" {
			return missing
		}
		var state string
		var user, slug *string
		var deadline int64
		var scopes []string
		err := tx.QueryRow(ctx, `SELECT state,issuer,workspace,scopes,expires FROM overline.device_requests
 WHERE id=$1 AND verifier_hash=$2 AND client=$3 AND expires>$4 FOR UPDATE`, in.ID, digest(in.Verifier), in.Client, now).Scan(&state, &user, &slug, &scopes, &deadline)
		if errors.Is(err, pgx.ErrNoRows) {
			return missing
		}
		if err != nil {
			return err
		}
		out = object{"state": state}
		if state == "pending" {
			return nil
		}
		if _, err = tx.Exec(ctx, "DELETE FROM overline.device_requests WHERE id=$1", in.ID); err != nil {
			return err
		}
		if state == "deny" {
			return nil
		}
		if err = checkIssuance(ctx, tx, *slug, *user, now); err != nil {
			return err
		}
		if time.Now().UnixMilli() >= deadline {
			return missing
		}
		token, id := "dba_"+opaque(), uuid.NewString()
		expires := now + 3600000
		_, err = tx.Exec(ctx, `INSERT INTO overline.developer_keys(workspace,issuer,id,name,token_hash,scopes,created,expires,client)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, *slug, *user, id, "down bad "+strings.ToUpper(in.Client), digest(token), scopes, now, expires, in.Client)
		if err != nil {
			return err
		}
		out = object{"state": state, "workspace": *slug, "token": token, "expires": expires}
		return postgres.AuditDeveloper(ctx, tx, *slug, id, "Browser grant issued", now)
	})
	if err != nil {
		var e *failure
		if !errors.As(err, &e) {
			e = fail(500, "Sign-in unavailable.")
		}
		apihttp.JSON(w, e.status, object{"error": e.message})
		return
	}
	apihttp.JSON(w, 200, out)
}

func (h *handler) consent(w http.ResponseWriter, r *http.Request, id, slug, user string) error {
	if uuid.Validate(id) != nil {
		return missing
	}
	ctx := r.Context()
	var client, hash string
	var scopes []string
	var expires int64
	err := h.pool.QueryRow(ctx, `SELECT client,scopes,code_hash,expires FROM overline.device_requests
 WHERE id=$1 AND state='pending' AND attempts<5`, id).Scan(&client, &scopes, &hash, &expires)
	now := time.Now().UnixMilli()
	gone := fail(410, "Request expired or already answered. Start login again.")
	if errors.Is(err, pgx.ErrNoRows) || err == nil && expires <= now {
		return gone
	}
	if err != nil {
		return err
	}
	if r.Method == "GET" {
		apihttp.DashboardJSON(w, 200, object{"id": id, "client": client, "scopes": scopes, "expires": expires, "workspace": slug, "environment": h.origin, "grantMinutes": 60})
		return nil
	}
	if r.Method != "POST" {
		return missing
	}
	var in struct{ Decision, Workspace, Code string }
	if err = strictInput(r, &in); err != nil {
		return err
	}
	if in.Workspace != slug {
		return fail(403, "Workspace changed.")
	}
	if in.Decision != "approve" && in.Decision != "deny" {
		return fail(400, "Choose approve or deny.")
	}
	if in.Decision == "approve" && subtle.ConstantTimeCompare([]byte(hash), []byte(digest(id+strings.ToUpper(strings.TrimSpace(in.Code))))) != 1 {
		if _, err := h.pool.Exec(ctx, `UPDATE overline.device_requests SET attempts=attempts+1,
 state=CASE WHEN attempts>=4 THEN 'deny' ELSE state END
 WHERE id=$1 AND state='pending' AND attempts<5`, id); err != nil {
			return err
		}
		return fail(400, "Check your terminal code.")
	}
	tag, err := h.pool.Exec(ctx, `UPDATE overline.device_requests SET state=$2,workspace=$3,issuer=$4 WHERE id=$1 AND state='pending' AND attempts<5 AND expires>$5`, id, in.Decision, slug, user, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return gone
	}
	apihttp.DashboardJSON(w, 200, object{"state": in.Decision})
	return nil
}
