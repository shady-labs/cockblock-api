package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

var visitPattern = regexp.MustCompile(`^/admin/workspace/([^/]+)(/context|/api(?:/.*)?)?$`)

type administrator struct {
	ID, Handle, Hash string
	OwnerSince       *int64
	Until            int64
}

func authorized(ctx context.Context, tx pgx.Tx, token string, now int64) (administrator, error) {
	actor := administrator{Hash: digest(token)}
	var expires, granted int64
	err := tx.QueryRow(ctx, `SELECT s.user_id,s.expires,a.granted,a.owner_since,u.handle
  FROM overline.app_sessions s JOIN overline.app_users u ON s.user_id=u.id
  JOIN overline.platform_admins a ON a.user_id=s.user_id
  WHERE s.token_hash=$1 AND s.expires>$2 AND NOT u.suspended`, actor.Hash, now).
		Scan(&actor.ID, &expires, &granted, &actor.OwnerSince, &actor.Handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return actor, fail(403, "Platform administrator access required.")
	}
	if err != nil {
		return actor, err
	}
	issued := expires - sessionLife.Milliseconds()
	actor.Until = issued + time.Hour.Milliseconds()
	if issued < granted || (actor.OwnerSince != nil && issued < *actor.OwnerSince) || now >= actor.Until {
		return actor, fail(401, "Sign in again with your passkey.")
	}
	return actor, nil
}

func (a administrator) audit(ctx context.Context, tx pgx.Tx, action, target, detail string) error {
	_, err := tx.Exec(ctx, `INSERT INTO overline.admin_audit(id,actor,action,target,detail,created)
  VALUES($1,$2,$3,$4,$5,$6)`, uuid.NewString(), a.ID, action, target, detail, time.Now().UnixMilli())
	return err
}

type visit struct {
	Slug, Name string
	SelfServe  bool
	Expires    int64
}

func (a administrator) visit(ctx context.Context, tx pgx.Tx, id, operation string) (visit, error) {
	var v visit
	err := tx.QueryRow(ctx, `SELECT w.slug,w.name,w.self_serve,v.expires
  FROM overline.admin_visits v JOIN overline.workspaces w ON w.slug=v.workspace
  WHERE v.id=$1 AND v.session_hash=$2 AND v.actor=$3 AND v.expires>$4`,
		id, a.Hash, a.ID, time.Now().UnixMilli()).Scan(&v.Slug, &v.Name, &v.SelfServe, &v.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, fail(403, "Workspace access expired. Return to God Mode.")
	}
	if err == nil && operation != "" {
		err = a.audit(ctx, tx, "workspace request", v.Slug, operation)
	}
	return v, err
}

func (h *handler) admin(w http.ResponseWriter, r *http.Request, token, path string) error {
	ctx := r.Context()
	var input object
	manage := r.Method == "POST" && path == "/admin/manage"
	read := r.Method == "GET" || r.Method == "HEAD"
	match := visitPattern.FindStringSubmatch(path)
	api := match != nil && strings.HasPrefix(match[2], "/api")
	if manage {
		data, err := requestBody(r, 4096)
		if err != nil {
			return err
		}
		_ = json.Unmarshal(data, &input)
	} else if !api && (!read || (path != "/admin" && path != "/admin/overview" && match == nil)) {
		return missing
	}
	if token == "" {
		return signedOut
	}
	var body object
	var status = 200
	var tenant visit
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		actor, err := authorized(ctx, tx, token, now)
		if err != nil {
			return err
		}
		switch {
		case path == "/admin":
			status = 204
		case path == "/admin/overview":
			body, err = h.overview(ctx, tx, actor, now)
		case manage:
			body, err = actor.manage(ctx, tx, input)
		case match != nil:
			operation := ""
			if api && r.Method != "GET" {
				operation = visitOperation(r.Method, match[2])
			}
			tenant, err = actor.visit(ctx, tx, match[1], operation)
			if err != nil {
				return err
			}
			// Only the management routes are available during a visit. Recipient
			// confirmation stays on its separate one-time proof endpoint.
			if strings.HasPrefix(match[2], "/api/email-") {
				if match[2] != "/api/email-alerts" && !strings.HasPrefix(match[2], "/api/email-alerts/") {
					return missing
				}
				expected := r.Header.Values("X-Downbad-Workspace")
				if len(expected) != 1 || expected[0] != tenant.Slug || len(r.Header.Values("Authorization")) != 0 {
					return fail(403, "Reload the visited workspace before managing email alerts.")
				}
			}
			if match[2] == "/context" {
				workspace := object{"slug": tenant.Slug, "name": tenant.Name, "pilot": tenant.SelfServe}
				body = object{"user": object{"name": "Administrator"}, "workspace": workspace, "workspaces": []object{workspace}, "expires": tenant.Expires}
			} else {
				status = 204
			}
		}
		return err
	})
	if err != nil {
		var problem *failure
		if errors.As(err, &problem) && (problem.status == 401 || problem.status == 403) {
			if auditErr := h.auditDenial(ctx, token, input, match != nil); auditErr != nil {
				return auditErr
			}
		}
		return err
	}
	if api {
		if r.URL.EscapedPath() != r.URL.Path {
			return missing
		}
		if r.Method == "GET" && match[2] == "/api/workspace" {
			apihttp.JSON(w, 200, object{"slug": tenant.Slug, "name": tenant.Name, "selfServe": tenant.SelfServe, "expires": tenant.Expires})
			return nil
		}
		// The normal session stays untouched. Only the authorized visit's workspace
		// can reach the feature router, after the audit transaction has committed.
		req := r.Clone(ctx)
		req.URL.Path = "/app" + strings.TrimPrefix(r.URL.Path, "/admin/workspace/"+match[1])
		req.URL.RawPath = ""
		req.RequestURI = req.URL.RequestURI()
		h.dashboard(w, req, tenant.Slug)
	} else {
		apihttp.DashboardJSON(w, status, body)
	}
	return nil
}

func limit(value any, highest int) (int, error) {
	v, ok := value.(float64)
	if !ok || v != math.Trunc(v) || v < 0 || v > float64(highest) {
		return 0, fail(400, "Enter a valid limit.")
	}
	return int(v), nil
}

func (a administrator) manage(ctx context.Context, tx pgx.Tx, input object) (object, error) {
	action, _ := input["action"].(string)
	target, _ := input["target"].(string)
	if action == "capacity" {
		value, err := limit(input["value"], 10000)
		if err != nil {
			return nil, err
		}
		if err = lock(ctx, tx, "app_signup_gate"); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, "UPDATE overline.runtime SET value=$1 WHERE key='account_limit'", value); err != nil {
			return nil, err
		}
		return object{}, a.audit(ctx, tx, action, "accounts", strconv.Itoa(value))
	}
	if target == "" || len(utf16.Encode([]rune(target))) > 80 {
		return nil, fail(400, "Choose a target.")
	}
	switch action {
	case "grant-admin", "revoke-admin":
		if a.OwnerSince == nil || a.ID == target {
			return nil, fail(403, "Only the owner can change other accounts’ God Mode access.")
		}
		var result string
		err := tx.QueryRow(ctx, "SELECT overline.change_admin($1,$2,$3)", a.Hash, target, action == "grant-admin").Scan(&result)
		if err != nil {
			return nil, err
		}
		switch result {
		case "ok":
			return object{}, nil
		case "denied":
			return nil, fail(403, "Owner access required.")
		case "missing":
			return nil, fail(404, "Account not found.")
		case "suspended":
			return nil, fail(409, "Restore this account before granting access.")
		default:
			return nil, fail(409, "Access already changed. Refresh the account list.")
		}
	case "suspend", "restore", "revoke":
		return object{}, a.changeUser(ctx, tx, action, target)
	case "policy":
		return object{}, a.policy(ctx, tx, target, input)
	case "enter":
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM overline.workspaces WHERE slug=$1)", target).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, fail(404, "Workspace not found.")
		}
		id := uuid.NewString()
		now := time.Now()
		_, err := tx.Exec(ctx, "DELETE FROM overline.admin_visits WHERE expires<=$1 OR session_hash=$2", now.UnixMilli(), a.Hash)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "INSERT INTO overline.admin_visits(id,session_hash,actor,workspace,expires) VALUES($1,$2,$3,$4,$5)",
			id, a.Hash, a.ID, target, min(a.Until, now.Add(15*time.Minute).UnixMilli()))
		if err != nil {
			return nil, err
		}
		return object{"id": id}, a.audit(ctx, tx, action, target, "")
	case "exit":
		var slug string
		err := tx.QueryRow(ctx, "DELETE FROM overline.admin_visits WHERE id=$1 AND session_hash=$2 AND actor=$3 RETURNING workspace", target, a.Hash, a.ID).Scan(&slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return object{}, nil
		}
		if err != nil {
			return nil, err
		}
		return object{}, a.audit(ctx, tx, action, slug, "")
	default:
		return nil, fail(400, "Unknown action.")
	}
}

func (a administrator) changeUser(ctx context.Context, tx pgx.Tx, action, target string) error {
	var handle string
	err := tx.QueryRow(ctx, "SELECT handle FROM overline.app_users WHERE id=$1 FOR UPDATE", target).Scan(&handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(404, "Account not found.")
	}
	if err != nil {
		return err
	}
	var admin bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM overline.platform_admins WHERE user_id=$1)", target).Scan(&admin); err != nil {
		return err
	}
	if admin {
		return fail(403, "Administrator accounts are protected.")
	}
	if action != "revoke" {
		if _, err = tx.Exec(ctx, "UPDATE overline.app_users SET suspended=$2 WHERE id=$1", target, action == "suspend"); err != nil {
			return err
		}
	}
	if action != "restore" {
		if _, err = tx.Exec(ctx, "DELETE FROM overline.app_sessions WHERE user_id=$1", target); err != nil {
			return err
		}
	}
	return a.audit(ctx, tx, action, target, handle)
}

func (a administrator) policy(ctx context.Context, tx pgx.Tx, target string, input object) error {
	agents, ok1 := input["agentSignup"].(bool)
	webhooks, ok2 := input["webhookSignup"].(bool)
	if !ok1 || !ok2 {
		return fail(400, "Choose both feature settings.")
	}
	monitors, err := limit(input["monitors"], 100)
	if err != nil {
		return err
	}
	hooks, err := limit(input["hooks"], 25)
	if err != nil {
		return err
	}
	servers, err := limit(input["servers"], 100)
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE overline.workspaces SET monitor_limit=$2,hook_limit=$3,server_limit=$4,
  agent_signup=$5,webhook_signup=$6 WHERE slug=$1`, target, monitors, hooks, servers, agents, webhooks)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return fail(404, "Workspace not found.")
	}
	return a.audit(ctx, tx, "policy", target, fmt.Sprintf("Monitors %d, hooks %d, servers %d, agents %t, webhooks %t", monitors, hooks, servers, agents, webhooks))
}
