package worker

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/network"
	"github.com/shady-labs/cockblock-api/internal/regional"
)

type monitor struct {
	Workspace, ID, Name, Kind        string
	Target                           *string
	Period, Timeout, Slow, Threshold int
	Published, Paused                bool
	Created, Due                     int64
	Heartbeat                        *int64
	Failures                         int
	State, Lease, Region             string
	LeaseUntil                       int64
}

const monitorFields = `m.workspace,m.id,m.name,m.kind,m.target,m.period,m.timeout,m.slow,m.threshold,
m.published,m.paused,m.created,m.due,m.heartbeat,m.failures,m.state,COALESCE(m.lease,''),m.region,COALESCE(m.lease_until,0)`

func (w *Worker) claimMonitors(ctx context.Context, workspace string, now time.Time, limit int, active ...string) ([]monitor, error) {
	rows, err := w.pool.Query(ctx, `WITH ready AS (
  SELECT id FROM overline.monitors
  WHERE workspace=$1 AND NOT paused AND due<=$2 AND (lease_until IS NULL OR lease_until<=$2)
  AND NOT (id=ANY(COALESCE($6::text[], '{}'::text[])))
  ORDER BY due,id LIMIT $3 FOR UPDATE SKIP LOCKED
 ) UPDATE overline.monitors m SET lease=$4,lease_until=$5 FROM ready
 WHERE m.workspace=$1 AND m.id=ready.id RETURNING `+monitorFields,
		workspace, now.UnixMilli(), limit, rand.Text(), now.Add(90*time.Second).UnixMilli(), active)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[monitor])
}

func (m monitor) deadline() int64 {
	last := m.Created
	if m.Heartbeat != nil {
		last = *m.Heartbeat
	}
	return last + (int64(m.Period)+int64(m.Timeout))*1000
}

func probe(ctx context.Context, m monitor, now time.Time) network.Result {
	if m.Kind == "heartbeat" {
		switch {
		case now.UnixMilli() > m.deadline():
			return network.Result{State: "down", Detail: "Heartbeat missed"}
		case m.Heartbeat != nil:
			return network.Result{State: "operational", Detail: "Heartbeat received"}
		default:
			return network.Result{State: "pending", Detail: "Waiting for a heartbeat"}
		}
	}
	if m.Target == nil {
		if m.Kind == "http" {
			return network.Result{}
		}
		return network.Result{State: "down", Detail: "Invalid URL"}
	}
	if m.Kind == "http" && m.Region != regional.Default {
		return regional.Check(ctx, m.Region, *m.Target, m.Timeout, m.Slow)
	}
	actual := os.Getenv("VERCEL_REGION")
	if m.Kind == "http" && (actual != "" || os.Getenv("VERCEL") != "") && actual != m.Region {
		return network.Result{}
	}
	result := network.Probe(ctx, m.Kind, *m.Target, time.Duration(m.Timeout)*time.Second, m.Slow)
	if ctx.Err() != nil {
		return network.Result{}
	}
	if m.Kind == "http" {
		result.Region = actual
		if actual == "" {
			result.Region = "local"
		}
	}
	return result
}

func (m monitor) next(result network.Result, now int64) (state string, failures int, due int64, event string) {
	state = result.State
	if state == "down" {
		failures = m.Failures + 1
		if failures < m.Threshold {
			state = m.State
		}
	}
	period := int64(m.Period) * 1000
	due = now + period
	// Keep probes on the original schedule across tick jitter and probe latency.
	// Skip missed slots instead of issuing a burst after a delayed worker.
	if m.Kind != "heartbeat" && m.Due > 0 && m.Due <= now && period > 0 {
		due -= (now - m.Due) % period
	}
	if m.Kind == "heartbeat" && m.deadline() >= now {
		due = min(due, m.deadline()+1)
	}
	switch {
	case state == "down" && m.State != "down":
		event = "down"
	case m.State == "down" && (state == "operational" || state == "degraded"):
		event = "recovery"
	}
	return
}

func same[T comparable](a, b *T) bool { return a == b || (a != nil && b != nil && *a == *b) }

// Keep the observed sample, monitor state, transition and outbox writes in one
// transaction. A heartbeat or manual edit during a probe supersedes the claim.
func (w *Worker) recordCheck(ctx context.Context, snapshot monitor, result network.Result, now int64) error {
	return pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+monitorFields+` FROM overline.monitors m WHERE m.workspace=$1 AND m.id=$2 FOR UPDATE`, snapshot.Workspace, snapshot.ID)
		if err != nil {
			return err
		}
		m, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[monitor])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if m.Lease == "" || m.Lease != snapshot.Lease || m.LeaseUntil <= now {
			return nil
		}
		if m.Paused || m.Region != snapshot.Region || m.Timeout != snapshot.Timeout || m.Slow != snapshot.Slow || m.Period != snapshot.Period || m.Due != snapshot.Due || !same(m.Target, snapshot.Target) || !same(m.Heartbeat, snapshot.Heartbeat) {
			_, err = tx.Exec(ctx, "UPDATE overline.monitors SET lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2", m.Workspace, m.ID)
			return err
		}
		state, failures, due, event := m.next(result, now)
		if m.Region != regional.Default {
			due = now + int64(m.Period)*1000
		}
		var actual, slow, code, duration any
		if m.Kind == "http" {
			local := m.Region == regional.Default && result.Region == "local" && os.Getenv("VERCEL") == "" && os.Getenv("VERCEL_REGION") == ""
			if result.State == "" || (!local && result.Region != m.Region) {
				_, err = tx.Exec(ctx, `UPDATE overline.monitors SET due=$3,coverage_gap=$4,lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2`, m.Workspace, m.ID, due, now)
				return err
			}
			if !local {
				actual = result.Region
			}
			slow, duration = m.Slow, result.Duration
			if result.Code > 0 {
				code = result.Code
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO overline.checks(workspace,monitor,time,state,latency,detail,probe_region,slow_ms,http_status,duration_ms)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, m.Workspace, m.ID, now, result.State, result.Latency, result.Detail, actual, slow, code, duration)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE overline.monitors SET state=$3,failures=$4,due=$5,checked=$6,coverage_gap=NULL,lease=NULL,lease_until=NULL
    WHERE workspace=$1 AND id=$2`, m.Workspace, m.ID, state, failures, due, now)
		if err != nil || event == "" {
			return err
		}
		incident, err := transition(ctx, tx, m, event, now)
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id FROM overline.subscriptions WHERE workspace=$1 AND enabled
  AND (monitor IS NULL OR monitor=$2) AND (event='both' OR event=$3) ORDER BY id FOR SHARE`, m.Workspace, m.ID, event)
		if err != nil {
			return err
		}
		hooks, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, hook := range hooks {
			data := map[string]any{"monitor": map[string]string{"id": m.ID, "name": m.Name, "type": m.Kind}, "incident": incident, "state": state, "detail": result.Detail}
			if err := enqueue(ctx, tx, m.Workspace, hook, event, data, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func transition(ctx context.Context, tx pgx.Tx, m monitor, event string, now int64) (*string, error) {
	var id, state, message string
	var err error
	if event == "down" {
		id = uuid.NewString()
		state, message = "investigating", "Monitoring checks detected an outage."
		_, err = tx.Exec(ctx, `INSERT INTO overline.incidents(workspace,id,monitor,title,impact,state,published,automatic,opened)
  VALUES($1,$2,$3,$4,'major',$5,$6,true,$7)`, m.Workspace, id, m.ID, m.Name+" is unavailable", state, m.Published, now)
	} else {
		state, message = "resolved", "Monitoring checks are passing again."
		err = tx.QueryRow(ctx, `UPDATE overline.incidents SET state='resolved',resolved=$3
   WHERE workspace=$1 AND id=(SELECT id FROM overline.incidents WHERE workspace=$1 AND monitor=$2
    AND automatic AND resolved IS NULL ORDER BY opened DESC LIMIT 1 FOR UPDATE) RETURNING id`, m.Workspace, m.ID, now).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO overline.incident_updates(workspace,incident,time,state,message)
 VALUES($1,$2,$3,$4,$5)`, m.Workspace, id, now, state, message)
	return &id, err
}

func enqueue(ctx context.Context, tx pgx.Tx, workspace, hook, event string, data map[string]any, now int64) error {
	id := uuid.NewString()
	data["deliveryId"], data["event"], data["workspace"] = id, event, workspace
	data["time"] = time.UnixMilli(now).UTC().Format("2006-01-02T15:04:05.000Z")
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO overline.outbox(workspace,id,subscription,event,payload,due,created)
 VALUES($1,$2,$3,$4,$5,$6,$6)`, workspace, id, hook, event, string(payload), now)
	return err
}

// One durable dispatch slot per remote region across edits and concurrent ticks.
func (w *Worker) reserve(ctx context.Context, m monitor) (bool, error) {
	if m.Kind != "http" || m.Region == regional.Default {
		return true, nil
	}
	tag, err := w.pool.Exec(ctx, `INSERT INTO overline.runtime(key,value) VALUES($1,$2)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value WHERE overline.runtime.value <= excluded.value-$3`, "probe_"+m.Region, w.now().UnixMilli(), regional.Interval*1000)
	return tag.RowsAffected() == 1, err
}
