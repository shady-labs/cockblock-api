package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/agents"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/features"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

var hostName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

type deviceInput struct {
	MonitorTarget string `json:"monitorTarget"`
	Port          *int   `json:"port"`
	Challenge     string `json:"challenge"`
	Progress      string `json:"progress"`
	Name          string `json:"name"`
	Platform      string `json:"platform"`
	Client        string `json:"client"`
	Access        string `json:"access"`
	ID            string `json:"id"`
	Verifier      string `json:"verifier"`
}

func strictInput(r *http.Request, v any) error {
	data, err := requestBody(r, 2048)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if !json.Valid(data) || dec.Decode(v) != nil {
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
		apihttp.JSON(w, 400, object{"error": "Expected a device request."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var out object
	var registrationErr *failure
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		if r.URL.Path == "/v1/authorization/start" {
			scopes := deviceScopes(in.Client, in.Access)
			if in.Client == "machine" && in.Access == "enroll" && hostName.MatchString(in.Name) && (in.Platform == "windows" || in.Platform == "linux" || in.Platform == "darwin") {
				scopes = []string{"agent:enroll"}
				if in.MonitorTarget != "" && !features.ValidCoverageTarget(in.MonitorTarget) {
					return fail(400, "Choose a public endpoint without credentials, query, fragment or secrets.")
				}
			} else if in.MonitorTarget != "" || in.Name != "" || in.Platform != "" || in.Port != nil {
				return fail(400, "Invalid machine.")
			}
			if !validDesktop(in.Port, in.Challenge) || in.Progress != "" || scopes == nil || in.ID != "" || in.Verifier != "" {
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
			_, err := tx.Exec(ctx, `INSERT INTO overline.device_requests(id,client,scopes,verifier_hash,code_hash,expires,machine_name,platform,callback_port,desktop_challenge,monitor_target)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),$9,NULLIF($10,''),NULLIF($11,''))`, id, in.Client, scopes, digest(verifier), digest(id+code), expires, in.Name, in.Platform, in.Port, in.Challenge, in.MonitorTarget)
			out = object{"id": id, "verifier": verifier, "code": code, "expires": expires}
			if in.MonitorTarget != "" {
				out["monitorTarget"] = in.MonitorTarget
			}
			if in.Port != nil {
				out["desktop"] = true
			}
			return err
		}
		if in.MonitorTarget != "" || in.Port != nil || in.Challenge != "" || uuid.Validate(in.ID) != nil || !validToken.MatchString(in.Verifier) || in.Access != "" || in.Name != "" || in.Platform != "" {
			return missing
		}
		var state, progress string
		var desktop bool
		var user, slug, machine, server *string
		var deadline int64
		var scopes []string
		err := tx.QueryRow(ctx, `SELECT state,issuer,workspace,scopes,expires,machine_name,server_id,callback_port IS NOT NULL,COALESCE(machine_progress,'') FROM overline.device_requests
 WHERE id=$1 AND verifier_hash=$2 AND client=$3 AND expires>$4 FOR UPDATE`, in.ID, digest(in.Verifier), in.Client, now).Scan(&state, &user, &slug, &scopes, &deadline, &machine, &server, &desktop, &progress)
		if errors.Is(err, pgx.ErrNoRows) {
			return missing
		}
		if err != nil {
			return err
		}
		if in.Progress != "" && (server == nil || in.Client != "machine" || state != "approve" || (in.Progress != "failed" && in.Progress != "running")) {
			return fail(400, "Invalid install progress.")
		}
		out = object{"state": state}
		if state == "pending" {
			if in.Client == "machine" {
				out["enrollmentState"] = "pending"
			}
			return nil
		}
		if in.Client == "machine" && state == "approve" {
			if progress == "failed" {
				out = object{"state": "failed"}
				return nil
			}
			if server != nil {
				out, err = pollMachine(ctx, tx, in, *slug, *server)
				return err
			}
			code := "ovi_" + opaque()
			sid, err := agents.Register(ctx, tx, *slug, *machine, *user, code)
			var problem *features.Error
			if errors.As(err, &problem) {
				if !desktop {
					return fail(problem.Status, problem.Message)
				}
				// Persist registration refusal so the browser can offer recovery.
				registrationErr = fail(problem.Status, problem.Message)
				_, err = tx.Exec(ctx, "UPDATE overline.device_requests SET machine_progress='failed' WHERE id=$1", in.ID)
				return err
			}
			if err != nil {
				return err
			}
			now = time.Now().UnixMilli()
			if now >= deadline {
				return missing
			}
			_, err = tx.Exec(ctx, "UPDATE overline.device_requests SET server_id=$2,expires=$3,ticket_hash=$4 WHERE id=$1", in.ID, sid, now+900000, digest(code))
			out = object{"state": "install", "install": code, "enrollmentState": "unclaimed"}
			return err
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
	if err == nil && registrationErr != nil {
		err = registrationErr
	}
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
	var client, hash, machine, platform, challenge, proposed string
	var port *int
	var scopes []string
	var expires int64
	err := h.pool.QueryRow(ctx, `SELECT client,scopes,code_hash,expires,COALESCE(machine_name,''),COALESCE(platform,''),callback_port,COALESCE(desktop_challenge,''),COALESCE(monitor_target,'') FROM overline.device_requests
 WHERE id=$1 AND state='pending' AND attempts<5`, id).Scan(&client, &scopes, &hash, &expires, &machine, &platform, &port, &challenge, &proposed)
	now := time.Now().UnixMilli()
	gone := fail(410, "Request expired or already answered. Start login again.")
	if errors.Is(err, pgx.ErrNoRows) && r.Method == "GET" {
		progress, err := h.machineProgress(ctx, id, slug, user, now)
		if err != nil {
			return err
		}
		apihttp.DashboardJSON(w, 200, progress)
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) || err == nil && expires <= now {
		return gone
	}
	if err != nil {
		return err
	}
	if r.Method == "GET" {
		if client == "machine" {
			view := object{"id": id, "client": client, "name": machine, "platform": platform, "scopes": scopes, "expires": expires, "workspace": slug, "environment": h.origin}
			if proposed != "" {
				view["monitorTarget"] = proposed
			}
			if port != nil {
				view["port"] = *port
			}
			apihttp.DashboardJSON(w, 200, view)
			return nil
		}
		apihttp.DashboardJSON(w, 200, object{"id": id, "client": client, "scopes": scopes, "expires": expires, "workspace": slug, "environment": h.origin, "grantMinutes": 60})
		return nil
	}
	if r.Method != "POST" {
		return missing
	}
	var in struct{ Decision, Workspace, Code, Proof, MonitorTarget string }
	if err = strictInput(r, &in); err != nil {
		return err
	}
	if in.Workspace != slug {
		return fail(403, "Workspace changed.")
	}
	if in.Decision != "approve" && in.Decision != "deny" {
		return fail(400, "Choose approve or deny.")
	}
	if in.Decision == "approve" && !validConsent(id, hash, challenge, in.Code, in.Proof) {
		if _, err := h.pool.Exec(ctx, `UPDATE overline.device_requests SET attempts=attempts+1,
 state=CASE WHEN attempts>=4 THEN 'deny' ELSE state END
 WHERE id=$1 AND state='pending' AND attempts<5`, id); err != nil {
			return err
		}
		if in.Proof != "" {
			return fail(400, "Unable to verify this device. Enter your local code instead.")
		}
		return fail(400, "Check your terminal code.")
	}
	if in.MonitorTarget != "" && (client != "machine" || in.Decision != "approve") {
		return fail(400, "Only machine approval can include a monitor.")
	}
	if in.Decision == "approve" && proposed != "" && in.MonitorTarget != proposed {
		return fail(409, "Review the requested endpoint before approving.")
	}
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		var expected any
		if in.MonitorTarget != "" {
			match, err := features.ApproveCoverage(ctx, tx, slug, in.MonitorTarget)
			if err != nil {
				var problem *features.Error
				if errors.As(err, &problem) {
					return fail(problem.Status, problem.Message)
				}
				return err
			}
			expected = match
		}
		tag, err := tx.Exec(ctx, `UPDATE overline.device_requests SET state=$2,workspace=$3,issuer=$4,
 monitor_target=NULLIF($6,''),coverage_expected=$7
 WHERE id=$1 AND state='pending' AND attempts<5 AND expires>$5`, id, in.Decision, slug, user, time.Now().UnixMilli(), in.MonitorTarget, expected)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return gone
		}
		return nil
	})
	if err != nil {
		return err
	}
	apihttp.DashboardJSON(w, 200, object{"state": in.Decision})
	return nil
}
