package emaildelivery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	verificationLifetime = 30 * time.Minute
	DailyLimit           = 300
	WorkspaceLimit       = 60
	maxAttempts          = 4
	maxAge               = 15 * time.Minute
)

type Job struct {
	sender    *Sender
	db        *pgxpool.Pool
	workspace string
	delivery  delivery
}

// Reserve the UTC day and tenant allowance together before any network call.
// Count attempts (including retries and lost leases) conservatively. No provider
// access or customer-controlled operations happen under the budget row locks.
func reserve(ctx context.Context, tx pgx.Tx, workspace string, now time.Time, want int) (int, error) {
	day := now.UTC().Format(time.DateOnly)
	scope := day + ":" + workspace
	_, err := tx.Exec(ctx, `INSERT INTO overline.email_quota(day,used) VALUES ($1,0),($2,0) ON CONFLICT DO NOTHING`, day, scope)
	if err != nil {
		return 0, err
	}
	var global, tenant int
	if err := tx.QueryRow(ctx, "SELECT used FROM overline.email_quota WHERE day=$1 FOR UPDATE", day).Scan(&global); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(ctx, "SELECT used FROM overline.email_quota WHERE day=$1 FOR UPDATE", scope).Scan(&tenant); err != nil {
		return 0, err
	}
	take := max(0, min(want, DailyLimit-global, WorkspaceLimit-tenant))
	if take > 0 {
		_, err = tx.Exec(ctx, "UPDATE overline.email_quota SET used=used+$3 WHERE day IN ($1,$2)", day, scope, take)
	}
	return take, err
}

const eligible = `((o.event='verify' AND NOT r.verified AND o.rule IS NULL)
     OR (r.verified AND o.event<>'verify' AND EXISTS (
        SELECT 1 FROM overline.email_rules e JOIN overline.email_targets t ON t.workspace=e.workspace AND t.rule=e.id
        WHERE e.workspace=o.workspace AND e.id=o.rule AND t.recipient=r.id AND e.enabled AND (
          o.event='test'
          OR (e.source='monitors' AND EXISTS (SELECT 1 FROM overline.monitors m WHERE m.workspace=o.workspace AND m.id=o.payload->>'resource' AND NOT m.paused AND m.checked IS NOT NULL))
          OR (e.source='servers' AND EXISTS (SELECT 1 FROM overline.servers v WHERE v.workspace=o.workspace AND v.id=o.payload->>'resource'))
        ))))`

// Preserve ordering per rule, resource and recipient, including retries. A slow
// destination never stalls another recipient. Disable cancels queued deliveries.
func (s *Sender) Claim(ctx context.Context, db *pgxpool.Pool, workspace string, now time.Time, limit int) ([]Job, error) {
	if s == nil || limit <= 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var jobs []Job
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE overline.email_outbox SET state='failed',detail='Delivery expired',lease=NULL,lease_until=NULL
   WHERE workspace=$1 AND state='queued' AND (lease_until IS NULL OR lease_until<=$2)
   AND (created<=$3 OR attempts>=$4)`, workspace, now.UnixMilli(), now.Add(-maxAge).UnixMilli(), maxAttempts)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE overline.email_outbox o SET state='cancelled', detail='Source or destination unavailable', lease=NULL,lease_until=NULL
 FROM overline.email_recipients r WHERE o.workspace=$1 AND o.workspace=r.workspace AND o.recipient=r.id
 AND o.state='queued' AND NOT `+eligible, workspace)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT o.id,o.recipient,r.email,o.event,o.created,o.attempts,o.payload
   FROM overline.email_outbox o JOIN overline.email_recipients r ON r.workspace=o.workspace AND r.id=o.recipient
   WHERE o.workspace=$1 AND o.state='queued' AND o.due<=$2 AND (o.lease_until IS NULL OR o.lease_until<=$2)
    AND `+eligible+`
    AND NOT EXISTS (
      SELECT 1 FROM overline.email_outbox p WHERE p.workspace=o.workspace AND p.rule=o.rule AND p.recipient=o.recipient
       AND p.state='queued' AND (p.created,p.id)<(o.created,o.id) AND p.payload->>'resource'=o.payload->>'resource')
    ORDER BY (o.event IN ('verify','test')) DESC,o.due,o.id LIMIT $3 FOR UPDATE OF o,r SKIP LOCKED`, workspace, now.UnixMilli(), min(3, limit))
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (delivery, error) {
			var d delivery
			err := row.Scan(&d.id, &d.recipient, &d.address, &d.event, &d.created, &d.attempts, &d.data)
			return d, err
		})
		if err != nil || len(items) == 0 {
			return err
		}
		available, err := reserve(ctx, tx, workspace, now, len(items))
		if err != nil {
			return err
		}
		for i, d := range items {
			if i >= available {
				_, err = tx.Exec(ctx, `UPDATE overline.email_outbox SET state='failed',detail='Daily email limit reached',lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2`, workspace, d.id)
				if err != nil {
					return err
				}
				continue
			}
			if d.event == "verify" {
				sum := sha256.Sum256([]byte(s.verificationToken(workspace, d.id)))
				_, err = tx.Exec(ctx, `UPDATE overline.email_recipients SET token_hash=$3, expires=$4 WHERE workspace=$1 AND id=$2 AND NOT verified`, workspace, d.recipient, hex.EncodeToString(sum[:]), d.created+verificationLifetime.Milliseconds())
				if err != nil {
					return err
				}
			}
			d.lease = rand.Text()
			d.attempts++
			_, err = tx.Exec(ctx, `UPDATE overline.email_outbox SET attempts=$3,lease=$4,lease_until=$5 WHERE workspace=$1 AND id=$2`, workspace, d.id, d.attempts, d.lease, now.Add(90*time.Second).UnixMilli())
			if err != nil {
				return err
			}
			jobs = append(jobs, Job{s, db, workspace, d})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

func (j Job) Run(ctx context.Context, now func() time.Time) error {
	d := j.delivery
	// Recheck admission after the claim commits. A removed target, rotated
	// lease, cancelled retry or superseded verification can no longer send.
	var valid bool
	err := j.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM overline.email_outbox o JOIN overline.email_recipients r
 ON r.workspace=o.workspace AND r.id=o.recipient
 WHERE o.workspace=$1 AND o.id=$2 AND o.lease=$3 AND o.state='queued' AND o.lease_until>$4 AND r.email=$5 AND `+eligible+`)`,
		j.workspace, d.id, d.lease, now().UnixMilli(), d.address).Scan(&valid)
	if err != nil || !valid {
		return err
	}
	out := j.sender.send(ctx, j.workspace, d)
	state := "failed"
	due := now()
	if out.accepted {
		state = "accepted"
	} else if out.retry && d.attempts < maxAttempts {
		due = due.Add((30 * time.Second) << (d.attempts - 1))
		if due.Before(time.UnixMilli(d.created).Add(maxAge)) {
			state = "queued"
		}
	}
	_, err = j.db.Exec(ctx, `UPDATE overline.email_outbox SET state=$4,detail=$5,due=$6,lease=NULL,lease_until=NULL
  WHERE workspace=$1 AND id=$2 AND lease=$3 AND state='queued'`, j.workspace, d.id, d.lease, state, out.detail, due.UnixMilli())
	return err
}
