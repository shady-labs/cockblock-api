package monitorapi

import (
	"context"
	"errors"
)

var (
	ErrUnauthorized = errors.New("workspace authorization failed")
	ErrNotFound     = errors.New("resource not found")
)

type Monitor struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Type             string    `json:"type"`
	Target           *string   `json:"target"`
	Status           string    `json:"status"`
	IntervalSeconds  int       `json:"intervalSeconds"`
	TimeoutSeconds   int       `json:"timeoutSeconds"`
	SlowMS           int       `json:"slowMs"`
	FailureThreshold int       `json:"failureThreshold"`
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

// Workspace reads share a scoped snapshot for authorization and data.
// The caller never supplies a workspace slug.
type Store interface {
	ReadWorkspace(ctx context.Context, key string, read func(WorkspaceReader) error) error
}

type DashboardStore interface {
	DashboardSession(ctx context.Context, token string, now int64) (*Session, error)
	ReadDashboard(ctx context.Context, token string, now int64, read func(WorkspaceReader) error) error
}

type Session struct {
	User       SessionUser      `json:"user"`
	Admin      bool             `json:"admin"`
	Workspace  SessionWorkspace `json:"workspace"`
	Workspaces []WorkspaceLink  `json:"workspaces"`
}

type SessionUser struct {
	Name string `json:"name"`
}

type WorkspaceLink struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type SessionWorkspace struct {
	WorkspaceLink
	Pilot bool `json:"pilot"`
}

type WorkspaceReader interface {
	List(ctx context.Context, recent int) ([]Monitor, error)
	Get(ctx context.Context, id string) (Monitor, error)
	History(ctx context.Context, id string, limit int, before int64) ([]Check, error)
}
