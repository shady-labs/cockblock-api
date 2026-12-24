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
			SELECT id FROM overline.outbox
			WHERE workspace=$1 AND state='queued' AND due<=$2
				AND (lease_until IS NULL OR lease_until<=$2)
			ORDER BY due,id LIMIT $3 FOR UPDATE SKIP LOCKED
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
