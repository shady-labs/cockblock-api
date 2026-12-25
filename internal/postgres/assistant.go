package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func ApprovalsEnabled() bool { return os.Getenv("DOWNBAD_MCP_APPROVALS") == "1" }

func recordCall(ctx context.Context, tx pgx.Tx, a DeveloperAccess, id, tool, decision, outcome, plan string) error {
	_, err := tx.Exec(ctx, `INSERT INTO overline.assistant_events(workspace,id,key_id,tool,decision,outcome,created,plan_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,nullif($8,''))`, a.Slug, id, a.KeyID, tool, decision, outcome, time.Now().UnixMilli(), plan)
	return err
}
func (s *Store) RecordCall(ctx context.Context, a DeveloperAccess, id, tool, decision, outcome string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return recordCall(ctx, tx, a, id, tool, decision, outcome, "") })
}

type AssistantPlan struct {
	ID          string `json:"id"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Visibility  string `json:"visibility"`
	Expires     int64  `json:"expires"`
	State       string `json:"state"`
	Digest      string `json:"digest"`
	fingerprint string
}

var ErrInvalidPlan = errors.New("invalid or unavailable proposal")

func validChange(action, target, value string) bool {
	switch action {
	case "monitor.slowMs":
		n, e := strconv.Atoi(value)
		return uuid.Validate(target) == nil && e == nil && n >= 0 && n <= 45000 && strconv.Itoa(n) == value
	case "alert.enabled":
		return uuid.Validate(target) == nil && (value == "true" || value == "false")
	case "status.theme":
		return target == "status-page" && (value == "light" || value == "graphite")
	}
	return false
}

// Lock the resource and bind its configuration, excluding volatile telemetry.
// Only a bounded field diff leaves this layer. Endpoints and secrets stay private.
func (p *AssistantPlan) snapshot(ctx context.Context, tx pgx.Tx, slug string) error {
	var row pgx.Row
	switch p.Action {
	case "monitor.slowMs":
		row = tx.QueryRow(ctx, `SELECT slow::text,'Publication unchanged',jsonb_build_array(name,kind,target,period,timeout,slow,threshold,published,paused)::text FROM overline.monitors WHERE workspace=$1 AND id=$2 AND kind IN ('tcp','http') FOR UPDATE`, slug, p.Target)
	case "alert.enabled":
		row = tx.QueryRow(ctx, `SELECT enabled::text,'Existing webhook delivery only',jsonb_build_array(name,url,monitor,event,enabled)::text FROM overline.subscriptions WHERE workspace=$1 AND id=$2 FOR UPDATE`, slug, p.Target)
	case "status.theme":
		row = tx.QueryRow(ctx, `SELECT page_theme,CASE WHEN page_enabled THEN 'Public page appearance only' ELSE 'Page remains private' END,jsonb_build_array(page_title,page_description,page_theme,page_enabled)::text FROM overline.workspaces WHERE slug=$1 FOR UPDATE`, slug)
	default:
		return ErrInvalidPlan
	}
	var config string
	err := row.Scan(&p.Before, &p.Visibility, &config)
	p.fingerprint = hashCredential(config)
	return err
}
func (p AssistantPlan) digest(slug, key string) string {
	p.Digest = ""
	raw, _ := json.Marshal([]any{slug, key, p, p.fingerprint})
	return hashCredential(string(raw))
}
func (s *Store) Propose(ctx context.Context, a DeveloperAccess, correlation, action, target, value string) (AssistantPlan, error) {
	p := AssistantPlan{ID: uuid.NewString(), Action: action, Target: target, After: value, State: "pending"}
	if a.Client != "mcp" || !slices.Contains(a.Scopes, "changes:propose") || !validChange(action, target, value) {
		return p, ErrInvalidPlan
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		var expiry int64
		if err := tx.QueryRow(ctx, `SELECT expires FROM overline.developer_keys WHERE workspace=$1 AND id=$2 AND revoked IS NULL AND expires>$3 FOR UPDATE`, a.Slug, a.KeyID, now).Scan(&expiry); err != nil {
			return err
		}
		if err := p.snapshot(ctx, tx, a.Slug); err != nil {
			return err
		}
		if p.Before == p.After {
			return ErrInvalidPlan
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM overline.assistant_plans WHERE workspace=$1 AND key_id=$2 AND state='pending' AND expires>$3`, a.Slug, a.KeyID, now).Scan(&count); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id,expires,digest FROM overline.assistant_plans WHERE workspace=$1 AND key_id=$2 AND state='pending' AND expires>$3 AND action=$4 AND target=$5 AND proposed=$6 AND fingerprint=$7 LIMIT 1`, a.Slug, a.KeyID, now, action, target, value, p.fingerprint).Scan(&p.ID, &p.Expires, &p.Digest)
		if errors.Is(err, pgx.ErrNoRows) {
			if count >= 20 {
				return ErrInvalidPlan
			}
			p.Expires = min(expiry, now+300000)
			p.Digest = p.digest(a.Slug, a.KeyID)
			_, err = tx.Exec(ctx, `INSERT INTO overline.assistant_plans(workspace,id,key_id,action,target,prior,proposed,visibility,fingerprint,digest,expires)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, a.Slug, p.ID, a.KeyID, p.Action, p.Target, p.Before, p.After, p.Visibility, p.fingerprint, p.Digest, p.Expires)
		}
		if err != nil {
			return err
		}
		return recordCall(ctx, tx, a, correlation, "propose_change", "allow", "success", p.ID)
	})
	return p, err
}

func (p AssistantPlan) apply(ctx context.Context, tx pgx.Tx, slug string) error {
	if !validChange(p.Action, p.Target, p.After) {
		return ErrInvalidPlan
	}
	switch p.Action {
	case "monitor.slowMs":
		v, _ := strconv.Atoi(p.After)
		_, err := tx.Exec(ctx, "UPDATE overline.monitors SET slow=$3 WHERE workspace=$1 AND id=$2", slug, p.Target, v)
		return err
	case "alert.enabled":
		_, err := tx.Exec(ctx, "UPDATE overline.subscriptions SET enabled=$3 WHERE workspace=$1 AND id=$2", slug, p.Target, p.After == "true")
		return err
	case "status.theme":
		_, err := tx.Exec(ctx, "UPDATE overline.workspaces SET page_theme=$2 WHERE slug=$1", slug, p.After)
		return err
	}
	return ErrInvalidPlan
}

// Only the granting user's browser session can confirm. The state transition,
// resource update and audit entry commit together. Retrying never reapplies.
func ReviewPlan(ctx context.Context, pool *pgxpool.Pool, slug, user, id, digest, decision string) (string, error) {
	state := "rejected"
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var p AssistantPlan
		var a DeveloperAccess
		a.Slug = slug
		var expiry int64
		var revoked bool
		err := tx.QueryRow(ctx, `SELECT p.id,p.key_id,p.action,p.target,p.prior,p.proposed,p.visibility,p.fingerprint,p.digest,p.expires,p.state,k.expires,k.revoked IS NOT NULL OR u.suspended
 FROM overline.assistant_plans p JOIN overline.developer_keys k ON k.workspace=p.workspace AND k.id=p.key_id JOIN overline.app_users u ON u.id=k.issuer
 WHERE p.workspace=$1 AND p.id=$2 AND k.issuer=$3 AND k.client='mcp' AND 'changes:propose'=ANY(k.scopes)
 FOR UPDATE OF p,k`, slug, id, user).Scan(&p.ID, &a.KeyID, &p.Action, &p.Target, &p.Before, &p.After, &p.Visibility, &p.fingerprint, &p.Digest, &p.Expires, &p.State, &expiry, &revoked)
		if err != nil {
			return err
		}
		audit := func(result, decision string) error {
			return recordCall(ctx, tx, a, uuid.NewString(), "review_change", decision, result, id)
		}
		if digest != p.Digest {
			return audit("mismatch", "deny")
		}
		if p.State != "pending" {
			if p.State == "applied" && decision == "approve" || p.State == "cancelled" && decision == "cancel" {
				state = p.State
				return audit("replay", "deny")
			}
			return audit(p.State, "deny")
		}
		verdict := "deny"
		switch {
		case revoked:
			state = "revoked"
		case time.Now().UnixMilli() >= min(p.Expires, expiry):
			state = "expired"
		case decision == "cancel":
			state = "cancelled"
		case decision != "approve" || !ApprovalsEnabled():
			return audit("disabled", "deny")
		default:
			err = p.snapshot(ctx, tx, slug)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				state = "stale"
			case err != nil:
				return err
			case p.digest(slug, a.KeyID) != p.Digest:
				state = "stale"
			case time.Now().UnixMilli() >= min(p.Expires, expiry):
				state = "expired"
			default:
				if err = p.apply(ctx, tx, slug); err != nil {
					return err
				}
				state = "applied"
				verdict = "allow"
			}
		}
		if _, err = tx.Exec(ctx, "UPDATE overline.assistant_plans SET state=$3 WHERE workspace=$1 AND id=$2", slug, id, state); err != nil {
			return err
		}
		return audit(state, verdict)
	})
	return state, err
}
