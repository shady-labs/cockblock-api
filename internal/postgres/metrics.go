package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Append the raw observation and update each tier in the report transaction.
// Totals and counts allow weighted averages even with irregular reporting.
func RecordMetrics(ctx context.Context, tx pgx.Tx, workspace, server string, stamp int64, data map[string]any) error {
	n := func(k string) float64 { return float64(data[k].(int64)) }
	_, err := tx.Exec(ctx, `INSERT INTO overline.server_metrics AS m
 (workspace,server,resolution,bucket,samples,cpu,memory,disk,rx,tx,cpu_peak,memory_peak,disk_peak,rx_peak,tx_peak)
 SELECT $1,$2,r, CASE WHEN r=0 THEN $3::bigint ELSE $3::bigint/ (1000*r)*(1000*r) END,
 1,$4,$5,$6,$7,$8,$4,$5,$6,$7,$8 FROM unnest(ARRAY[0,300,3600,86400]) r
 ON CONFLICT(workspace,server,resolution,bucket) DO UPDATE SET
 samples=m.samples+1,cpu=m.cpu+excluded.cpu,memory=m.memory+excluded.memory,disk=m.disk+excluded.disk,
 rx=m.rx+excluded.rx,tx=m.tx+excluded.tx,
 cpu_peak=greatest(m.cpu_peak,excluded.cpu),memory_peak=greatest(m.memory_peak,excluded.memory),
 disk_peak=greatest(m.disk_peak,excluded.disk),rx_peak=greatest(m.rx_peak,excluded.rx),tx_peak=greatest(m.tx_peak,excluded.tx)`,
		workspace, server, stamp, n("cpu"), 100*n("memoryUsed")/n("memory"), 100*n("diskUsed")/n("disk"), n("rx")/1000, n("tx")/1000)
	return err
}

func PruneMetrics(ctx context.Context, pool *pgxpool.Pool, workspace string, now int64) error {
	_, err := pool.Exec(ctx, `DELETE FROM overline.server_metrics m USING (VALUES(0,1),(300,7),(3600,30),(86400,90)) tier(r,days)
 WHERE workspace=$1 AND resolution=tier.r AND bucket < $2::bigint-tier.days::bigint*86400000`, workspace, now)
	return err
}

// Resolution and slot sizes are seconds. Select one tier per chart.
var metricRanges = map[string][3]int{
	"1m": {0, 30, 2}, "5m": {0, 30, 10}, "10m": {0, 30, 20}, "15m": {0, 30, 30},
	"1h": {0, 120, 30}, "6h": {0, 600, 36}, "24h": {300, 3600, 24},
	"7d": {300, 21600, 28}, "30d": {3600, 86400, 30}, "90d": {86400, 86400, 90},
}

func ServerHistory(ctx context.Context, pool *pgxpool.Pool, workspace, id, span string) (json.RawMessage, error) {
	cfg, ok := metricRanges[span]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	width := int64(cfg[1]) * 1000
	now := time.Now().UnixMilli()
	end := (now/width + 1) * width
	var raw json.RawMessage
	err := pool.QueryRow(ctx, `SELECT json_build_object('until',$4::bigint,'width',$5::bigint,'slots',$6::int,'items',coalesce((
 SELECT json_agg(t ORDER BY t.time) FROM (
 SELECT bucket/$5::bigint*$5::bigint AS time,sum(samples) AS count,
 ARRAY[sum(cpu),sum(memory),sum(disk),sum(rx),sum(tx)] AS sums,
 ARRAY[max(cpu_peak),max(memory_peak),max(disk_peak),max(rx_peak),max(tx_peak)] AS peaks
 FROM overline.server_metrics
 WHERE workspace=$1 AND server=$2 AND resolution=$3 AND bucket >= $4::bigint-$5::bigint*$6::int AND bucket<$4
 GROUP BY 1) t),'[]'::json))
 FROM overline.servers WHERE workspace=$1 AND id=$2`, workspace, id, cfg[0], end, width, cfg[2]).Scan(&raw)
	return raw, err
}
