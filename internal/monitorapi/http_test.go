package monitorapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const validToken = "ovl_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type testReader struct{}
type testStore struct{ err error }

func (s testStore) ReadWorkspace(_ context.Context, _ string, read func(WorkspaceReader) error) error {
	if s.err != nil {
		return s.err
	}
	return read(testReader{})
}
func (testReader) List(_ context.Context, recent int) ([]Monitor, error) {
	if recent == 0 {
		return nil, nil
	}
	return []Monitor{{ID: "abc", RecentChecks: &[]Sample{}}}, nil
}
func (testReader) Get(_ context.Context, id string) (Monitor, error) {
	if id != "abc" {
		return Monitor{}, ErrNotFound
	}
	return Monitor{ID: id, Status: "pending"}, nil
}
func (testReader) History(context.Context, string, int, int64) ([]Check, error) {
	return nil, nil
}

func TestMonitorRoutes(t *testing.T) {
	for _, test := range []struct {
		name, method, path, authorization string
		status                            int
		contains                          string
		storeErr                          error
	}{
		{"missing authorization", "GET", "/v1/monitors", "", 401, "workspace API key", nil},
		{"invalid workspace", "GET", "/v1/monitors?recentChecks=0", validToken, 401, "workspace API key", ErrUnauthorized},
		{"list with no items", "GET", "/v1/monitors", validToken, 200, `"items":[]`, nil},
		{"explicit history", "GET", "/v1/monitors?recentChecks=0x2", validToken, 200, `"recentChecks":[]`, nil},
		{"duplicate parameter uses first", "GET", "/v1/monitors?recentChecks=1&recentChecks=31", validToken, 200, `"recentChecks":[]`, nil},
		{"invalid limit", "GET", "/v1/monitors?recentChecks=0", validToken, 400, "between 1 and 30", nil},
		{"invalid semicolon", "GET", "/v1/monitors?recentChecks=2;", validToken, 400, "between 1 and 30", nil},
		{"missing before validation", "GET", "/v1/monitors/def/checks?limit=0", validToken, 404, "Resource not found", nil},
		{"history with no items", "GET", "/v1/monitors/abc/checks", validToken, 200, `"items":[]`, nil},
		{"unsupported writes", "POST", "/v1/monitors", validToken, 404, "Resource not found", nil},
		{"storage error redacted", "GET", "/v1/monitors", validToken, 500, "Unexpected service error", errors.New("connection details")},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := New(testStore{err: test.storeErr}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest(test.method, test.path, nil)
			if test.authorization != "" {
				req.Header.Set("Authorization", "Bearer "+test.authorization)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.contains) || !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("response = %d %s, want %d with %q", rec.Code, rec.Body, test.status, test.contains)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private read response can be cached")
			}
			if (rec.Header().Get("WWW-Authenticate") != "") != (test.status == http.StatusUnauthorized) {
				t.Fatal("unexpected Bearer challenge")
			}
		})
	}
}
