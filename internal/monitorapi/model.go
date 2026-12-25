package monitorapi

import (
	"context"
	"errors"
)

var (
	ErrNotFound = errors.New("resource not found")
)

type Monitor struct {
	Freshness        string    `json:"freshness,omitempty"`
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Type             string    `json:"type"`
	Target           *string   `json:"target"`
	Status           string    `json:"status"`
	IntervalSeconds  int       `json:"intervalSeconds"`
	TimeoutSeconds   int       `json:"timeoutSeconds"`
	SlowMS           int       `json:"slowMs"`
	FailureThreshold int       `json:"failureThreshold"`
	Visibility       string    `json:"visibility"`
	Published        bool      `json:"published"`
	Paused           bool      `json:"paused"`
	CheckedAt        *int64    `json:"checkedAt"`
	CreatedAt        int64     `json:"createdAt"`
	RecentChecks     *[]Sample `json:"recentChecks,omitempty"`
}

type Sample struct {
	Time    int64  `json:"time"`
	State   string `json:"state"`
	Latency *int   `json:"latency"`
}

type Check struct {
	Sample
	Detail string `json:"detail"`
}

type WorkspaceReader interface {
	List(ctx context.Context, recent int) ([]Monitor, error)
	Get(ctx context.Context, id string) (Monitor, error)
	Analytics(ctx context.Context, id, span string) (any, error)
	History(ctx context.Context, id string, limit int, before int64) ([]Check, error)
}
