package identity

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func (h *handler) activity(w http.ResponseWriter, r *http.Request, slug, user string) error {
	ctx := r.Context()
	cursor := r.URL.Query().Get("cursor")
	if cursor != "" && uuid.Validate(cursor) != nil {
		return fail(400, "Invalid activity cursor.")
	}
	const limit = 25
	now := time.Now().UnixMilli()
	rows, err := h.pool.Query(ctx, `SELECT a.id,a.tool,k.client,k.issuer AS actor,a.created,a.decision,a.outcome,a.plan_id AS "planId"
 FROM overline.assistant_events a JOIN overline.developer_keys k ON k.workspace=a.workspace AND k.id=a.key_id
 WHERE a.workspace=$1 AND a.created>=$3 AND ($2='' OR (a.created,a.id)<(SELECT created,id FROM overline.assistant_events WHERE workspace=$1 AND id=$2))
 ORDER BY a.created DESC,a.id DESC LIMIT $4`, slug, cursor, now-30*86400000, limit+1)
	if err != nil {
		return err
	}
	events, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return err
	}
	next := ""
	if len(events) > limit {
		events = events[:limit]
		next = events[limit-1]["id"].(string)
	}
	ids := []string{}
	for _, event := range events {
		if id, ok := event["planId"].(string); ok {
			ids = append(ids, id)
		}
	}
	rows, err = h.pool.Query(ctx, `SELECT p.id,p.action,p.target,p.prior AS "before",p.proposed AS "after",p.visibility,p.expires,p.digest,
 CASE WHEN p.state!='pending' THEN p.state WHEN k.revoked IS NOT NULL THEN 'revoked' WHEN least(p.expires,k.expires)<=$3 THEN 'expired' ELSE 'pending' END AS state
 FROM overline.assistant_plans p JOIN overline.developer_keys k ON k.workspace=p.workspace AND k.id=p.key_id
 WHERE p.workspace=$1 AND k.issuer=$2 AND ((p.state='pending' AND p.expires>$3) OR p.id=ANY($4::text[]))
 ORDER BY p.expires DESC,p.id`, slug, user, now, ids)
	if err != nil {
		return err
	}
	plans, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return err
	}
	apihttp.DashboardJSON(w, 200, object{"events": events, "nextCursor": next, "plans": plans, "writesEnabled": postgres.ApprovalsEnabled()})
	return nil
}
func (h *handler) review(w http.ResponseWriter, r *http.Request, id, slug, user string) error {
	if r.Method != "POST" || uuid.Validate(id) != nil {
		return missing
	}
	var in struct{ Decision, Workspace, Digest string }
	if err := strictInput(r, &in); err != nil {
		return err
	}
	if in.Workspace != slug {
		return fail(403, "Workspace changed.")
	}
	if in.Decision != "approve" && in.Decision != "cancel" {
		return fail(400, "Choose approve or cancel.")
	}
	state, err := postgres.ReviewPlan(r.Context(), h.pool, slug, user, id, in.Digest, in.Decision)
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	if err != nil {
		return err
	}
	if state != "applied" && state != "cancelled" {
		return fail(409, "Approval unavailable. Refresh activity and review the current state.")
	}
	apihttp.DashboardJSON(w, 200, object{"state": state})
	return nil
}
