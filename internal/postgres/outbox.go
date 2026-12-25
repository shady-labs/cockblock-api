package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/shady-labs/cockblock-api/internal/outbox"
)

const deliveryLease = 90 * time.Second

func (s *Store) ClaimDeliveries(ctx context.Context, workspace string, now time.Time, limit int) ([]outbox.Delivery, error) {
	if limit < 1 || limit > outbox.BatchLimit {
		return nil, errors.New("invalid outbox batch limit")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := s.pool.Query(ctx, `
		WITH ready AS (
			SELECT o.id FROM overline.outbox o
 JOIN overline.subscriptions s ON o.workspace=s.workspace AND o.subscription=s.id
 WHERE o.workspace=$1 AND o.state='queued' AND o.due<=$2
 AND (o.lease_until IS NULL OR o.lease_until<=$2)
 AND (o.event='test' OR (s.enabled AND NOT EXISTS (
 SELECT 1 FROM overline.outbox p WHERE p.workspace=o.workspace AND p.subscription=o.subscription
 AND p.state='queued' AND p.event<>'test'
 AND (p.created,p.transition_order)<(o.created,o.transition_order)
 AND (p.payload::jsonb#>>'{monitor,id}'=o.payload::jsonb#>>'{monitor,id}'
 OR p.payload::jsonb#>>'{server,id}'=o.payload::jsonb#>>'{server,id}'))))
 ORDER BY o.due,o.id LIMIT $3 FOR UPDATE OF o SKIP LOCKED
		), claimed AS (
			UPDATE overline.outbox o SET lease=$4,lease_until=$5 FROM ready
			WHERE o.workspace=$1 AND o.id=ready.id
			RETURNING o.workspace,o.id,o.subscription,o.event,o.payload,o.lease,o.attempts,o.due
		)
		SELECT claimed.id,s.url,claimed.event,claimed.payload,claimed.lease,claimed.attempts
		FROM claimed JOIN overline.subscriptions s ON s.workspace=claimed.workspace AND s.id=claimed.subscription
		ORDER BY claimed.due,claimed.id`,
		workspace, now.UnixMilli(), limit, rand.Text(), now.Add(deliveryLease).UnixMilli(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	deliveries := make([]outbox.Delivery, 0, limit)
	for rows.Next() {
		var delivery outbox.Delivery
		if err := rows.Scan(&delivery.ID, &delivery.URL, &delivery.Event, &delivery.Payload, &delivery.Lease, &delivery.Attempts); err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, rows.Err()
}

func (s *Store) FinishDelivery(ctx context.Context, workspace string, delivery outbox.Delivery, completion outbox.Completion) (bool, error) {
	if delivery.Lease == "" || completion.Attempts != delivery.Attempts+1 {
		return false, errors.New("invalid outbox completion")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result, err := s.pool.Exec(ctx, `UPDATE overline.outbox
		SET attempts=$3,state=$4,due=$5,detail=$6,lease=NULL,lease_until=NULL
		WHERE workspace=$1 AND id=$2 AND lease=$7 AND state='queued' AND attempts=$8`,
		workspace, delivery.ID, completion.Attempts, completion.State, completion.Due.UnixMilli(),
		completion.Detail, delivery.Lease, delivery.Attempts,
	)
	return result.RowsAffected() == 1, err
}
