package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
)

type reader struct {
	ctx       context.Context
	tx        pgx.Tx
	workspace string
}

const columns = `m.id,m.name,m.kind,m.target,m.state,m.period,m.timeout,m.slow,
	m.threshold,m.published,m.paused,m.checked,m.created`

type scanner interface{ Scan(...any) error }

func scanMonitor(row scanner, includeRecent bool) (monitorapi.Monitor, error) {
	var item monitorapi.Monitor
	var recent []byte
	fields := []any{
		&item.ID, &item.Name, &item.Type, &item.Target, &item.Status, &item.IntervalSeconds,
		&item.TimeoutSeconds, &item.SlowMS, &item.FailureThreshold, &item.Published, &item.Paused,
		&item.CheckedAt, &item.CreatedAt,
	}
	if includeRecent {
		fields = append(fields, &recent)
	}
	if err := row.Scan(fields...); err != nil {
		return monitorapi.Monitor{}, err
	}
	if item.Paused {
		item.Status = "paused"
	}
	if includeRecent {
		var samples []monitorapi.Sample
		if err := json.Unmarshal(recent, &samples); err != nil {
			return monitorapi.Monitor{}, err
		}
		item.RecentChecks = &samples
	}
	return item, nil
}

func (r reader) List(_ context.Context, recent int) ([]monitorapi.Monitor, error) {
	query := "SELECT " + columns + " FROM overline.monitors m WHERE m.workspace=$1 ORDER BY m.created,m.id"
	args := []any{r.workspace}
	if recent > 0 {
		query = "SELECT " + columns + `, history.samples
			FROM overline.monitors m CROSS JOIN LATERAL (
				SELECT COALESCE(json_agg(c ORDER BY c.time DESC), '[]'::json) AS samples
				FROM (SELECT time,state,latency FROM overline.checks
					WHERE workspace=m.workspace AND monitor=m.id ORDER BY time DESC LIMIT $2) c
			) history WHERE m.workspace=$1 ORDER BY m.created,m.id`
		args = append(args, recent)
	}
	rows, err := r.tx.Query(r.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]monitorapi.Monitor, 0)
	for rows.Next() {
		item, err := scanMonitor(rows, recent > 0)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r reader) Get(_ context.Context, id string) (monitorapi.Monitor, error) {
	item, err := scanMonitor(r.tx.QueryRow(r.ctx, "SELECT "+columns+" FROM overline.monitors m WHERE m.workspace=$1 AND m.id=$2", r.workspace, id), false)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, monitorapi.ErrNotFound
	}
	return item, err
}

func (r reader) History(_ context.Context, id string, limit int, before int64) ([]monitorapi.Check, error) {
	rows, err := r.tx.Query(r.ctx, `SELECT time,state,latency,detail FROM overline.checks
		WHERE workspace=$1 AND monitor=$2 AND time<$3 ORDER BY time DESC LIMIT $4`, r.workspace, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]monitorapi.Check, 0)
	for rows.Next() {
		var item monitorapi.Check
		if err := rows.Scan(&item.Time, &item.State, &item.Latency, &item.Detail); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// ScopedMonitorReads is used only after dashboard or bearer authentication.
// The workspace is supplied by the credential resolver, never by request data.
func ScopedMonitorReads(pool *pgxpool.Pool, workspace string) func(context.Context, func(monitorapi.WorkspaceReader) error) error {
	return func(ctx context.Context, read func(monitorapi.WorkspaceReader) error) error {
		return (&Store{pool: pool}).snapshot(ctx, func(ctx context.Context, tx pgx.Tx) error {
			return read(reader{ctx: ctx, tx: tx, workspace: workspace})
		})
	}
}
