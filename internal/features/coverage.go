package features

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

var coverageChanged = &Error{409, "The selected monitor changed. Review the endpoint in Infrastructure."}

// ApproveCoverage checks quota and snapshots the existing private check, if
// any. Empty string means the user reviewed a new check. NULL is never approval.
func ApproveCoverage(ctx context.Context, tx pgx.Tx, slug, target string) (string, error) {
	q := request{ctx: ctx, tx: tx, slug: slug}
	v, err := parseCoverageTarget(target)
	if err != nil {
		return "", err
	}
	return q.coverageMatch(v)
}

// Match by canonical endpoint, never by a label, server address or DNS result.
// Workspace locking serializes decisions against ordinary monitor creation.
func (q *request) coverageMatch(v coverageTarget) (string, error) {
	l, err := q.limits(true)
	if err != nil {
		return "", err
	}
	items, err := postgres.CoverageCandidates(q.ctx, q.tx, q.slug, v.kind)
	if err != nil {
		return "", err
	}
	id := ""
	for _, m := range items {
		if m.Target == nil {
			continue
		}
		if !v.matches(m.Type, *m.Target) {
			continue
		}
		if id != "" || m.Paused || m.Published || m.Visibility != "private" {
			return "", &Error{409, "A matching check is paused, public or ambiguous. Review it in Monitors."}
		}
		id = m.ID
	}
	if id == "" {
		err = q.checkCapacity(l, "monitors")
	}
	return id, err
}

// A new check is due immediately. Reusing a monitor never changes its schedule,
// publication state or any notification settings.
func (q *request) applyCoverage(server, name, target string, expected *string) (object, error) {
	v, err := parseCoverageTarget(target)
	if err != nil {
		return nil, err
	}
	var current string
	var reported bool
	if err = q.row("SELECT name,jsonb_array_length(history)>0 FROM overline.servers WHERE workspace=$1 AND id=$2 FOR SHARE", server).Scan(&current, &reported); err != nil {
		return nil, err
	}
	if current != name || !reported {
		return nil, &Error{409, "Verify the server name and wait for its first report."}
	}
	id, err := q.coverageMatch(v)
	if err != nil {
		return nil, err
	}
	if expected != nil && *expected != "" && id != *expected {
		return nil, coverageChanged
	}
	created := id == ""
	if created {
		q.values = object{"type": v.kind, "name": v.name, "target": v.target}
		r, err := q.createMonitor()
		if err != nil {
			return nil, err
		}
		id = r.body.(object)["id"].(string)
	}
	if err = q.exec("INSERT INTO overline.monitor_servers(workspace,monitor,server) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", id, server); err != nil {
		return nil, err
	}
	return object{"state": "linked", "created": created, "monitorId": id}, nil
}

func (q *request) addCoverage() (result, error) {
	target, _ := q.values["monitorTarget"].(string)
	server, _ := q.values["serverId"].(string)
	name, _ := q.values["expectedName"].(string)
	if len(q.values) != 3 || !linkID.MatchString(server) || name == "" || target == "" {
		return result{}, bad("Confirm the server and endpoint.")
	}
	data, err := q.applyCoverage(server, name, target, nil)
	return ok(data), err
}

// CompleteCoverage runs on the first accepted report and when a desktop agent
// confirms startup. Locking the device serializes the two orderings. The agent
// can neither see the outcome nor provide or change the approved endpoint.
func CompleteCoverage(ctx context.Context, tx pgx.Tx, slug, server string) error {
	var id, name, issuer, target, expected string
	var expires int64
	var ready bool
	err := tx.QueryRow(ctx, `SELECT id,machine_name,issuer,monitor_target,coverage_expected,expires,(callback_port IS NULL OR machine_progress='running') IS TRUE FROM overline.device_requests
 WHERE workspace=$1 AND server_id=$2 AND client='machine' AND state='approve' AND expires>$3
 AND coverage_expected IS NOT NULL AND coverage_monitor IS NULL AND coverage_failure IS NULL
 AND COALESCE(machine_progress,'')<>'failed' FOR UPDATE`, slug, server, time.Now().UnixMilli()).Scan(&id, &name, &issuer, &target, &expected, &expires, &ready)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ready {
		return nil
	}
	var monitor, created any
	// A quota change or stale selection must not discard accepted telemetry.
	err = pgx.BeginFunc(ctx, tx, func(sub pgx.Tx) error {
		var user string
		if err := sub.QueryRow(ctx, `SELECT m.user_id FROM overline.app_members m JOIN overline.app_users u ON m.user_id=u.id
 WHERE m.workspace=$1 AND m.user_id=$2 AND NOT u.suspended FOR SHARE OF m,u`, slug, issuer).Scan(&user); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return &Error{403, "Workspace access changed."}
			}
			return err
		}
		q := request{ctx: ctx, tx: sub, slug: slug}
		result, err := q.applyCoverage(server, name, target, &expected)
		if err != nil {
			return err
		}
		if time.Now().UnixMilli() >= expires {
			return &Error{410, "Setup expired."}
		}
		monitor, created = result["monitorId"], result["created"]
		return nil
	})
	var failure any
	if err != nil {
		var problem *Error
		if !errors.As(err, &problem) {
			return err
		}
		failure = problem.Message
	}
	_, err = tx.Exec(ctx, "UPDATE overline.device_requests SET coverage_monitor=$2,coverage_failure=$3,coverage_created=$4 WHERE id=$1", id, monitor, failure, created)
	return err
}
