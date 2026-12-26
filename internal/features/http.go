package features

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/monitorapi"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

type object = map[string]any

// Every feature statement takes the authenticated workspace as $1. No request
// field can select the workspace, including those in cross-resource references.
type request struct {
	ctx                context.Context
	tx                 pgx.Tx
	slug, method, path string
	r                  *http.Request
	input
}

func (q *request) args(args []any) []any { return append([]any{q.slug}, args...) }
func (q *request) row(sql string, args ...any) pgx.Row {
	return q.tx.QueryRow(q.ctx, sql, q.args(args)...)
}

func (q *request) one(sql string, args ...any) (object, error) {
	rows, err := q.tx.Query(q.ctx, sql, q.args(args)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToMap)
}

func (q *request) all(sql string, args ...any) ([]object, error) {
	rows, err := q.tx.Query(q.ctx, sql, q.args(args)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToMap)
}

func (q *request) exec(sql string, args ...any) error {
	_, err := q.tx.Exec(q.ctx, sql, q.args(args)...)
	return err
}

func (q *request) changed(sql string, args ...any) error {
	tag, err := q.tx.Exec(q.ctx, sql, q.args(args)...)
	if err == nil && tag.RowsAffected() == 0 {
		return missing
	}
	return err
}

type result struct {
	status int
	body   any
}

func ok(body any) result { return result{200, body} }
func (q *request) list(sql string, args ...any) (result, error) {
	rows, err := q.all(sql, args...)
	return ok(object{"items": rows}), err
}

// Serve accepts only canonical /v1 paths after authentication by the parent
// router. It commits writes before returning any status, including 204.
func Serve(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, workspace string) {
	path := r.URL.EscapedPath()
	resource, _, _ := strings.Cut(strings.TrimPrefix(path, "/v1/"), "/")
	if workspace == "" || !strings.HasPrefix(path, "/v1/") {
		apihttp.JSON(w, 404, object{"error": missing.Message})
		return
	}
	if resource == "monitors" && r.Method == "GET" {
		monitorapi.ServeScopedRead(w, r, postgres.ScopedMonitorReads(pool, workspace))
		return
	}
	serveResource(w, r, pool, workspace, resource)
}

func serveResource(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, workspace, resource string) {
	path := r.URL.EscapedPath()
	q := request{slug: workspace, method: r.Method, path: path, r: r}
	// Parse before acquiring the database connection. Some actions (check now,
	// test delivery) accept an empty body and intentionally skip this parser.
	if r.Method == "PATCH" || r.Method == "POST" && !strings.HasSuffix(path, "/check") && !strings.HasSuffix(path, "/test") {
		values, problem := Body(r)
		q.values = values
		if problem != nil {
			q.err = problem
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	q.ctx = ctx
	opts := pgx.TxOptions{}
	if r.Method == "GET" {
		opts = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}
	var response result
	err := pgx.BeginTxFunc(ctx, pool, opts, func(tx pgx.Tx) error {
		q.tx = tx
		var err error
		switch resource {
		case "email-alerts":
			response, err = q.emailAlerts()
		case "links":
			response, err = q.links()
		case "deployments":
			response, err = q.deployments()
		case "monitors":
			response, err = q.monitors()
		case "status-page":
			response, err = q.page()
		case "incidents":
			response, err = q.incidents()
		case "webhooks", "deliveries":
			response, err = q.alerts()
		default:
			return missing
		}
		return err
	})
	var problem *Error
	switch {
	case err == nil:
		apihttp.JSON(w, response.status, response.body)
	case errors.As(err, &problem):
		apihttp.JSON(w, problem.Status, object{"error": problem.Message})
	case errors.Is(err, pgx.ErrNoRows):
		apihttp.JSON(w, 404, object{"error": missing.Message})
	default:
		slog.Error("feature request failed", "feature", resource, "method", r.Method)
		apihttp.JSON(w, 500, object{"error": "Unexpected service error."})
	}
}

// Lock referenced rows until the incident or subscription is committed.
func (q *request) monitorReference() any {
	raw := q.values["monitorId"]
	if raw == nil || q.err != nil {
		return nil
	}
	id, ok := raw.(string)
	if !ok {
		q.check(bad("Choose a monitor in this workspace."))
		return nil
	}
	err := q.row("SELECT id FROM overline.monitors WHERE workspace=$1 AND id=$2 FOR KEY SHARE", id).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = bad("Choose a monitor in this workspace.")
	}
	q.check(err)
	return id
}
