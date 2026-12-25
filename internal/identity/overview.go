package identity

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// Retain the deployed overview's explicit allowlists. Do not expose token hashes,
// endpoint URLs, passkey material or raw agent history.
var overviewQueries = []struct {
	field, sql string
	needsTime  bool
}{
	{"users", `SELECT u.id,u.handle,u.name,u.created,u.suspended,
        EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id) AS admin,
        EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id AND a.owner_since IS NOT NULL) AS owner,
        (SELECT count(*)::int FROM overline.app_sessions s WHERE s.user_id=u.id AND s.expires>$1) AS sessions
        FROM overline.app_users u ORDER BY u.created DESC`, true},
	{"workspaces", `SELECT w.slug,w.name,u.handle,w.page_enabled,
        coalesce(w.monitor_limit,CASE WHEN w.self_serve THEN 3 ELSE 100 END) AS monitor_limit,
        coalesce(w.hook_limit,CASE WHEN w.self_serve THEN 3 ELSE 25 END) AS hook_limit,
        w.server_limit,w.agent_signup,w.webhook_signup,
        (SELECT count(*)::int FROM overline.monitors WHERE workspace=w.slug) AS monitors,
        (SELECT count(*)::int FROM overline.servers WHERE workspace=w.slug) AS servers,
        (SELECT count(*)::int FROM overline.subscriptions WHERE workspace=w.slug) AS hooks,
        (SELECT count(*)::int FROM overline.incidents WHERE workspace=w.slug AND resolved IS NULL) AS incidents
        FROM overline.workspaces w LEFT JOIN overline.app_members m ON m.workspace=w.slug
        LEFT JOIN overline.app_users u ON u.id=m.user_id ORDER BY w.created DESC`, false},
	{"monitors", `SELECT workspace,name,kind,state,paused,checked,failures
        FROM overline.monitors ORDER BY checked DESC NULLS LAST`, false},
	{"servers", `SELECT workspace,name,history->-1->>'time' AS seen,
        history->-1->>'cpu' AS cpu,history->-1->>'memoryUsed' AS used,history->-1->>'memory' AS memory,
        history->-1->>'diskUsed' AS disk_used,history->-1->>'disk' AS disk
        FROM overline.servers ORDER BY workspace,name`, false},
	{"deliveries", `SELECT workspace,event,state,attempts,created
        FROM overline.outbox ORDER BY created DESC LIMIT 50`, false},
	{"audit", `SELECT a.actor,a.action,a.target,a.detail,a.created,u.handle,a.decision,
        CASE WHEN a.action IN ('policy','enter','exit','workspace request')
          AND a.target NOT IN ('unknown','platform') THEN a.target END AS workspace,
        CASE WHEN a.decision='deny' THEN 'rejected'
             WHEN a.action='workspace request' THEN 'authorized'
             ELSE 'applied' END AS outcome
        FROM overline.admin_audit a LEFT JOIN overline.app_users u ON u.id=a.actor
        WHERE a.created >= $1::bigint - 7776000000 ORDER BY a.created DESC,a.id LIMIT 100`, true},
	{"settings", `SELECT
        (SELECT value FROM overline.runtime WHERE key='worker') AS heartbeat,
        (SELECT value FROM overline.runtime WHERE key='account_limit') AS capacity,
 (SELECT value FROM overline.runtime WHERE key='worker_completed') AS completed,
 (SELECT value FROM overline.runtime WHERE key='worker_failure' AND value>$1::bigint-900000) AS last_failure,
 (SELECT count(*) FROM overline.monitors WHERE NOT paused AND due<$1::bigint-90000) AS overdue,
 (SELECT min(due) FROM overline.outbox WHERE state='queued' AND due<=$1::bigint) AS oldest_due`, true},
}

func (h *handler) overview(ctx context.Context, tx pgx.Tx, actor administrator, now int64) (object, error) {
	body := object{"now": now, "until": actor.Until, "handle": actor.Handle, "canManageAdmins": actor.OwnerSince != nil}
	for _, entry := range overviewQueries {
		var args []any
		if entry.needsTime {
			args = []any{now}
		}
		rows, err := tx.Query(ctx, entry.sql, args...)
		if err != nil {
			return nil, err
		}
		data, err := pgx.CollectRows(rows, pgx.RowToMap)
		if err != nil {
			return nil, err
		}
		if entry.field != "settings" {
			body[entry.field] = data
			continue
		}
		settings := data[0]
		body[entry.field] = settings
		window := int64(30000)
		if h.scheduled {
			window = 90000
		}
		heartbeat, ok := settings["heartbeat"].(int64)
		body["worker"] = ok && now-heartbeat < window
	}
	return body, nil
}
