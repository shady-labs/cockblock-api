// Package publicapi implements the API routes that do not require a workspace session.
package publicapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

var (
	ErrPageNotFound = errors.New("status page not found")
	statusPath      = regexp.MustCompile(`^/status/([a-z][a-z0-9-]{2,39})(/data)?/?$`)
	heartbeatPath   = regexp.MustCompile(`^/heartbeat/([a-zA-Z0-9_-]{43})$`)
)

type Store interface {
	WorkerLastSeen(ctx context.Context) (*int64, error)
	PublicStatus(ctx context.Context, slug string, now int64, compact bool) (Snapshot, error)
	ReceiveHeartbeat(ctx context.Context, key string, now int64) (bool, error)
}

type Snapshot struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Theme       string      `json:"theme"`
	UpdatedAt   string      `json:"updatedAt"`
	Components  []Component `json:"components"`
	Incidents   []Incident  `json:"incidents"`
}

type Component struct {
	Freshness       string          `json:"freshness,omitempty"`
	CheckedAt       *int64          `json:"checkedAt,omitempty"`
	IntervalSeconds *int            `json:"intervalSeconds,omitempty"`
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	State           string          `json:"state"`
	Uptime          *float64        `json:"uptime"`
	Windows         json.RawMessage `json:"windows,omitempty"`
	Daily           json.RawMessage `json:"daily,omitempty"`
	Source          string          `json:"source,omitempty"`
}

type Incident struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Impact      string   `json:"impact"`
	State       string   `json:"state"`
	Opened      int64    `json:"opened"`
	Resolved    *int64   `json:"resolved"`
	Updates     []Update `json:"updates"`
	ComponentID *string  `json:"componentId,omitempty"`
}

type Update struct {
	Time    int64  `json:"time"`
	State   string `json:"state"`
	Message string `json:"message"`
}

type handler struct {
	store     Store
	logger    *slog.Logger
	now       func() time.Time
	freshness time.Duration
	fallback  http.Handler
}

func New(store Store, logger *slog.Logger, scheduled bool, fallback http.Handler) http.Handler {
	freshness := 30 * time.Second
	if scheduled {
		freshness = 90 * time.Second
	}
	return &handler{store: store, logger: logger, now: time.Now, freshness: freshness, fallback: fallback}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()
	switch r.Method {
	case http.MethodGet:
		switch path {
		case "/":
			apihttp.JSON(w, http.StatusOK, map[string]string{"service": "down bad", "api": "/v1", "health": "/health"})
			return
		case "/health":
			h.health(w, r)
			return
		}
		if match := statusPath.FindStringSubmatch(path); match != nil {
			page, err := h.store.PublicStatus(r.Context(), match[1], h.now().UnixMilli(), match[2] != "" && r.URL.Query().Get("history") != "1")
			h.respond(w, page, err, "public status")
			return
		}
	case http.MethodPost:
		if match := heartbeatPath.FindStringSubmatch(path); match != nil {
			found, err := h.store.ReceiveHeartbeat(r.Context(), match[1], h.now().UnixMilli())
			switch {
			case err != nil:
				h.respond(w, nil, err, "heartbeat")
			case !found:
				h.respond(w, nil, ErrPageNotFound, "heartbeat")
			default:
				apihttp.JSON(w, http.StatusNoContent, nil)
			}
			return
		}
	}
	h.fallback.ServeHTTP(w, r)
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	last, err := h.store.WorkerLastSeen(r.Context())
	if err != nil {
		h.respond(w, nil, err, "health")
		return
	}
	code, worker := http.StatusServiceUnavailable, "offline"
	if last != nil && h.now().UnixMilli()-*last < h.freshness.Milliseconds() {
		code, worker = http.StatusOK, "online"
	}
	apihttp.JSON(w, code, map[string]string{"api": "online", "worker": worker})
}

func (h *handler) respond(w http.ResponseWriter, body any, err error, operation string) {
	switch {
	case err == nil:
		apihttp.JSON(w, http.StatusOK, body)
	case errors.Is(err, ErrPageNotFound):
		apihttp.JSON(w, http.StatusNotFound, map[string]string{"error": "Resource not found."})
	default:
		h.logger.Error("public API operation failed", "operation", operation)
		apihttp.JSON(w, http.StatusInternalServerError, map[string]string{"error": "Unexpected service error."})
	}
}
