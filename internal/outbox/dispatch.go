// Package outbox dispatches durable webhook events using a pluggable transport.
package outbox

import (
	"context"
	"errors"
	"sync"
	"time"
)

const BatchLimit = 6

type Delivery struct {
	ID       string
	URL      string
	Event    string
	Payload  string
	Lease    string
	Attempts int
}

type Completion struct {
	Attempts int
	State    string
	Due      time.Time
	Detail   string
}

type Queue interface {
	ClaimDeliveries(ctx context.Context, workspace string, now time.Time, limit int) ([]Delivery, error)
	FinishDelivery(ctx context.Context, workspace string, delivery Delivery, completion Completion) (bool, error)
}

type Result struct {
	OK     bool
	Detail string
}

// Sender must enforce webhook egress policy and use Delivery.ID as the
// delivery idempotency key. It runs outside the claim transaction.
type Sender func(context.Context, Delivery) Result

type Dispatcher struct {
	Queue Queue
	Send  Sender
	Now   func() time.Time
}

// Run executes one bounded batch for a workspace. Scheduling and concurrency
// across workspaces belong to the process that invokes Run.
func (d Dispatcher) Run(ctx context.Context, workspace string) error {
	items, err := d.Queue.ClaimDeliveries(ctx, workspace, d.Now(), BatchLimit)
	if err != nil {
		return err
	}
	var running sync.WaitGroup
	failures := make(chan error, len(items))
	for _, delivery := range items {
		running.Go(func() {
			if ctx.Err() != nil {
				failures <- ctx.Err()
				return
			}
			result := d.Send(ctx, delivery)
			_, err := d.Queue.FinishDelivery(ctx, workspace, delivery, completion(delivery, result, d.Now()))
			if err != nil {
				failures <- err
			}
		})
	}
	running.Wait()
	close(failures)
	var result error
	for err := range failures {
		result = errors.Join(result, err)
	}
	return result
}

func completion(delivery Delivery, result Result, now time.Time) Completion {
	next := Completion{Attempts: delivery.Attempts + 1, Detail: result.Detail}
	// The existing queue persists a due date for terminal outcomes as well.
	backoff := 30 * time.Second * (1 << min(max(delivery.Attempts, 0), 3))
	next.Due = now.Add(backoff)
	switch {
	case result.OK:
		next.State = "delivered"
	case next.Attempts < 4 && delivery.Event != "test":
		next.State = "queued"
	default:
		next.State = "failed"
	}
	return next
}
