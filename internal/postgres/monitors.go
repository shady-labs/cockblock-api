package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
)

type reader struct {
	ctx       context.Context
	tx        pgx.Tx
	workspace string
}

const columns = `m.id,m.name,m.kind,CASE WHEN m.kind='http' THEN m.region ELSE '' END,m.coverage_gap,m.target,m.state,m.period,m.timeout,m.slow,
	m.threshold,m.published,m.paused,m.checked,m.created,
 CASE WHEN w.page_enabled AND m.published THEN
   CASE WHEN c.id IS NULL THEN 'status' ELSE 'both' END
 WHEN c.id IS NOT NULL THEN 'radar' ELSE 'private' END`

// The status page can show paused monitors. Radar only shows active,
// explicitly listed checks while the workspace page is enabled.
const monitorSource = ` FROM overline.monitors m
 JOIN overline.workspaces w ON w.slug=m.workspace
 LEFT JOIN catalog c ON w.page_enabled AND ` + radarMatch

type scanner interface{ Scan(...any) error }

func scanMonitor(row scanner, includeRecent bool) (monitorapi.Monitor, error) {
	var item monitorapi.Monitor
	var recent []byte
	fields := []any{
		&item.ID, &item.Name, &item.Type, &item.Region, &item.CoverageGap, &item.Target, &item.Status, &item.IntervalSeconds,
		&item.TimeoutSeconds, &item.SlowMS, &item.FailureThreshold, &item.Published, &item.Paused,
		&item.CheckedAt, &item.CreatedAt, &item.Visibility,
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
	item.Freshness = observation(item.Status, item.CheckedAt, &item.IntervalSeconds, time.Now().UnixMilli())
	if item.CoverageGap != nil && !item.Paused {
		item.Freshness = "stale"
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
	fields, source := columns, monitorSource
	args := append(catalogArgs(), r.workspace)
	if recent > 0 {
		fields += ", history.samples"
		source += ` CROSS JOIN LATERAL (
 SELECT COALESCE(json_agg(h ORDER BY h.time DESC), '[]'::json) AS samples
 FROM (SELECT time,state,latency FROM overline.checks
 WHERE workspace=m.workspace AND monitor=m.id ORDER BY time DESC LIMIT $6) h
 ) history`
		args = append(args, recent)
	}
	query := radarCatalog + " SELECT " + fields + source + " WHERE m.workspace=$5 ORDER BY m.created,m.id"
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
	item, err := scanMonitor(r.tx.QueryRow(r.ctx, radarCatalog+" SELECT "+columns+monitorSource+" WHERE m.workspace=$5 AND m.id=$6", append(catalogArgs(), r.workspace, id)...), false)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, monitorapi.ErrNotFound
	}
	return item, err
}

func (r reader) History(_ context.Context, id string, limit int, before int64) ([]monitorapi.Check, error) {
	rows, err := r.tx.Query(r.ctx, `SELECT time,state,latency,detail,probe_region,slow_ms,http_status,duration_ms FROM overline.checks
		WHERE workspace=$1 AND monitor=$2 AND time<$3 ORDER BY time DESC LIMIT $4`, r.workspace, id, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]monitorapi.Check, 0)
	for rows.Next() {
		var item monitorapi.Check
		if err := rows.Scan(&item.Time, &item.State, &item.Latency, &item.Detail, &item.Region, &item.SlowMS, &item.HTTPStatus, &item.DurationMS); err != nil {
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

// CoverageCandidates shares the normal visibility predicate, locks potential
// matches until commit and returns at most the workspace's bounded inventory.
func CoverageCandidates(ctx context.Context, tx pgx.Tx, workspace, kind string) ([]monitorapi.Monitor, error) {
	rows, err := tx.Query(ctx, radarCatalog+" SELECT "+columns+monitorSource+" WHERE m.workspace=$5 AND m.kind=$6 ORDER BY m.id FOR SHARE OF m", append(catalogArgs(), workspace, kind)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []monitorapi.Monitor
	for rows.Next() {
		item, err := scanMonitor(rows, false)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
