// Package worker schedules leased checks and durable webhook deliveries.
// The caller owns the timer or the authenticated cron endpoint, never both.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/emaildelivery"
	"github.com/shady-labs/cockblock-api/internal/network"
	"github.com/shady-labs/cockblock-api/internal/outbox"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

const (
	checksPerTenant = 12
	checkLimit      = 24
	deliveryLimit   = 12
)

type Worker struct {
	pool  *pgxpool.Pool
	queue outbox.Queue
	email *emaildelivery.Sender
	send  outbox.Sender
	probe func(context.Context, monitor, time.Time) network.Result
	now   func() time.Time

	// Only one scheduling cycle may advance these fields at a time. Probes
	// and sends run outside this gate and outside all database transactions.
	gate                       chan struct{}
	jobs                       []*job
	cursor                     int
	pruneAt, inspectAt, seenAt time.Time
}
type job struct {
	done                 chan struct{}
	workspace, monitorID string
	deliveries           int
	err                  error
}

func New(pool *pgxpool.Pool) *Worker {
	return &Worker{pool: pool, email: emaildelivery.New(), queue: postgres.FromPool(pool), send: network.Send, probe: probe, now: time.Now, gate: make(chan struct{}, 1)}
}

// Pulse schedules a local daemon cycle. The context must outlive this call.
func (w *Worker) Pulse(ctx context.Context) error {
	jobs, err := w.schedule(ctx)
	if err != nil {
		return w.recordCycle(ctx, err)
	}
	// A live loop is not proof that work finished.
	for _, j := range jobs {
		if !finished(j) {
			return nil
		}
		err = errors.Join(err, j.err)
	}
	return w.recordCycle(ctx, err)
}

// Tick waits for all work already running or claimed in the current cycle.
// A serverless request must not return while its own tasks are still running.
func (w *Worker) Tick(ctx context.Context) error {
	jobs, err := w.schedule(ctx)
	for _, j := range jobs {
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-j.done:
			err = errors.Join(err, j.err)
		}
	}
	return w.recordCycle(ctx, err)
}

func (w *Worker) recordCycle(ctx context.Context, cause error) error {
	key := "worker_completed"
	if cause != nil {
		key = "worker_failure"
	}
	_, e := w.pool.Exec(ctx, `INSERT INTO overline.runtime(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=GREATEST(overline.runtime.value,EXCLUDED.value)`, key, w.now().UnixMilli())
	return errors.Join(cause, e)
}

func (w *Worker) start(workspace, monitorID string, deliveries int, run func() error) {
	j := &job{done: make(chan struct{}), workspace: workspace, monitorID: monitorID, deliveries: deliveries}
	w.jobs = append(w.jobs, j)
	go func() {
		defer close(j.done)
		j.err = run()
		if j.err != nil {
			slog.Error("Worker task failed", "check", monitorID != "", "deliveries", deliveries)
		}
	}()
}

func finished(j *job) bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// An edit or new heartbeat can invalidate a DB lease mid-probe. Keep the
// in-process exclusion until that socket closes, even after lease invalidation.
func (w *Worker) capacity(workspace string) (int, int, []string) {
	var checks, deliveries int
	var active []string
	for _, j := range w.jobs {
		if finished(j) {
			continue
		}
		if j.monitorID != "" {
			checks++
			if workspace == j.workspace {
				active = append(active, j.monitorID)
			}
		}
		deliveries += j.deliveries
	}
	return min(checksPerTenant, checkLimit-checks), min(outbox.BatchLimit, deliveryLimit-deliveries), active
}

func (w *Worker) schedule(ctx context.Context) ([]*job, error) {
	select {
	case w.gate <- struct{}{}:
		defer func() { <-w.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for _, j := range w.jobs {
		if finished(j) && j.err != nil {
			_ = w.recordCycle(ctx, j.err)
		}
	}
	w.jobs = slices.DeleteFunc(w.jobs, finished)
	err := w.cycle(ctx)
	return slices.Clone(w.jobs), err
}

func (w *Worker) cycle(ctx context.Context) error {
	rows, err := w.pool.Query(ctx, "SELECT slug FROM overline.workspaces ORDER BY slug")
	if err != nil {
		return err
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	now := w.now()
	// Email shares the global delivery budget, but Brevo latency or a
	// temporary database error must not prevent checks and webhook dispatch.
	if w.email != nil && !now.Before(w.inspectAt) {
		_, n, _ := w.capacity("")
		if n = min(3, n); n > 0 {
			cursor := w.cursor
			w.start("", "", n, func() error { return w.emailCycle(ctx, now, cursor, n) })
		}
	}
	for i := range tenants {
		workspace := tenants[(w.cursor+i)%len(tenants)]
		if !now.Before(w.pruneAt) {
			if err := w.prune(ctx, workspace, now); err != nil {
				return err
			}
		}
		checks, _, active := w.capacity(workspace)
		if checks > 0 {
			due, err := w.claimMonitors(ctx, workspace, now, checks, active...)
			if err != nil {
				return err
			}
			for _, m := range due {
				w.start(workspace, m.ID, 0, func() error {
					var result network.Result
					allowed, err := w.reserve(ctx, m)
					if err != nil {
						return err
					}
					if allowed {
						result = w.probe(ctx, m, w.now())
					}
					return w.recordCheck(ctx, m, result, w.now().UnixMilli())
				})
			}
		}
		if !now.Before(w.inspectAt) {
			if err := w.infrastructure(ctx, workspace, now.UnixMilli()); err != nil {
				return err
			}
		}
		_, deliveries, _ := w.capacity(workspace)
		if deliveries > 0 {
			items, err := w.queue.ClaimDeliveries(ctx, workspace, now, deliveries)
			if err != nil {
				return err
			}
			if len(items) > 0 {
				w.start(workspace, "", len(items), func() error {
					dispatcher := outbox.Dispatcher{Queue: batch{w.queue, items}, Send: w.send, Now: w.now}
					return dispatcher.Run(ctx, workspace)
				})
			}
		}
	}
	if len(tenants) > 0 {
		w.cursor = (w.cursor + 1) % len(tenants)
	}
	if !now.Before(w.inspectAt) {
		w.inspectAt = now.Add(10 * time.Second)
	}
	if !now.Before(w.pruneAt) {
		if _, err := w.pool.Exec(ctx, "DELETE FROM overline.email_quota WHERE day<$1", now.UTC().AddDate(0, 0, -2).Format(time.DateOnly)); err != nil {
			return err
		}
		if _, err := w.pool.Exec(ctx, "DELETE FROM overline.email_limits WHERE started<$1", now.Add(-48*time.Hour).UnixMilli()); err != nil {
			return err
		}
		w.pruneAt = now.Add(time.Hour)
	}
	if !now.Before(w.seenAt) {
		_, err := w.pool.Exec(ctx, `INSERT INTO overline.runtime(key,value) VALUES('worker',$1)
    ON CONFLICT (key) DO UPDATE SET value=GREATEST(overline.runtime.value,EXCLUDED.value)`, now.UnixMilli())
		if err != nil {
			return err
		}
		w.seenAt = now.Add(10 * time.Second)
	}
	return nil
}

func (w *Worker) prune(ctx context.Context, workspace string, now time.Time) error {
	if err := postgres.PruneMetrics(ctx, w.pool, workspace, now.UnixMilli()); err != nil {
		return err
	}
	cutoff := now.Add(-30 * 24 * time.Hour).UnixMilli()
	for _, query := range []string{
		"DELETE FROM overline.assistant_events WHERE workspace=$1 AND created<$2",
		"DELETE FROM overline.email_outbox WHERE workspace=$1 AND created<$2",
		"DELETE FROM overline.assistant_plans WHERE workspace=$1 AND expires<$2",
	} {
		if _, err := w.pool.Exec(ctx, query, workspace, cutoff); err != nil {
			return err
		}
	}
	if _, err := w.pool.Exec(ctx, "DELETE FROM overline.device_requests WHERE expires<=$1", now.UnixMilli()); err != nil {
		return err
	}
	_, err := w.pool.Exec(ctx, "DELETE FROM overline.checks WHERE workspace=$1 AND time<$2", workspace, now.Add(-90*24*time.Hour).UnixMilli())
	if err != nil {
		return err
	}
	_, err = w.pool.Exec(ctx, "DELETE FROM overline.outbox WHERE workspace=$1 AND created<$2 AND state<>'queued'", workspace, now.Add(-30*24*time.Hour).UnixMilli())
	return err
}

// The scheduler has already claimed these rows under the global delivery
// budget. Reuse the outbox dispatcher's retry policy and fenced completion.
type batch struct {
	outbox.Queue
	items []outbox.Delivery
}

func (b batch) ClaimDeliveries(context.Context, string, time.Time, int) ([]outbox.Delivery, error) {
	return b.items, nil
}
