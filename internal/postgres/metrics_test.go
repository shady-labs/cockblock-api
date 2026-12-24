package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"testing"
	"time"
)

func checkMetricStorage(t *testing.T, ctx context.Context, s *Store) {
	t.Helper()
	now := time.Now().UnixMilli()/15000*15000 - 1000
	_, err := s.pool.Exec(ctx, "INSERT INTO overline.servers(workspace,id,name,token_hash,created) VALUES('pilot','abc','fixture','sample-server',0)")
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for i, age := range []int64{0, 0, 2, 9, 40, 100} {
			data := map[string]any{"cpu": int64(10 + 20*i), "memory": int64(10), "memoryUsed": int64(5), "disk": int64(20), "diskUsed": int64(4), "rx": int64(5000), "tx": int64(1000)}
			if err := RecordMetrics(ctx, tx, "pilot", "abc", now-age*86400000-int64(i), data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = PruneMetrics(ctx, s.pool, "pilot", now); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"1m", "1h", "6h", "24h", "7d", "30d", "90d"} {
		raw, e := ServerHistory(ctx, s.pool, "pilot", "abc", r)
		if e != nil {
			t.Fatal(e)
		}
		var response struct {
			Items []struct {
				Count       int
				Sums, Peaks []float64
			}
		}
		if json.Unmarshal(raw, &response) != nil || len(response.Items) == 0 {
			t.Fatalf("bad history %s", raw)
		}
		if r == "90d" {
			last := response.Items[len(response.Items)-1]
			if last.Count != 2 || last.Peaks[0] != 30 || last.Sums[0] != 40 || last.Sums[3] != 10 {
				t.Fatal(last)
			}
		}
	}
	if _, e := ServerHistory(ctx, s.pool, "other", "abc", "90d"); !errors.Is(e, pgx.ErrNoRows) {
		t.Fatal("cross-workspace metrics")
	}
	var counts []int
	if err = s.pool.QueryRow(ctx, "SELECT array_agg(n ORDER BY resolution) FROM (SELECT resolution,sum(samples)::int n FROM overline.server_metrics WHERE workspace='pilot' GROUP BY resolution) x").Scan(&counts); err != nil || len(counts) != 4 || counts[0] != 2 || counts[1] != 3 || counts[2] != 4 || counts[3] != 5 {
		t.Fatalf("%v %v", counts, err)
	}
}
