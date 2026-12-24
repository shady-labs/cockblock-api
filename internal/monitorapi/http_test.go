package monitorapi

import (
	"context"
	"encoding/json"
	"errors"

	"net/http/httptest"
	"strings"
	"testing"
)

type testReader struct{}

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
func (testReader) Analytics(context.Context, string, string) (any, error) { return nil, nil }
func (testReader) History(context.Context, string, int, int64) ([]Check, error) {
	return nil, nil
}

func TestMonitorRoutes(t *testing.T) {
	for _, test := range []struct {
		name, method, path string
		status             int
		contains           string
		storeErr           error
	}{
		{"list with no items", "GET", "/v1/monitors", 200, `"items":[]`, nil},
		{"explicit history", "GET", "/v1/monitors?recentChecks=0x2", 200, `"recentChecks":[]`, nil},
		{"duplicate parameter uses first", "GET", "/v1/monitors?recentChecks=1&recentChecks=31", 200, `"recentChecks":[]`, nil},
		{"invalid limit", "GET", "/v1/monitors?recentChecks=0", 400, "between 1 and 30", nil},
		{"invalid semicolon", "GET", "/v1/monitors?recentChecks=2;", 400, "between 1 and 30", nil},
		{"missing before validation", "GET", "/v1/monitors/def/checks?limit=0", 404, "Resource not found", nil},
		{"history with no items", "GET", "/v1/monitors/abc/checks", 200, `"items":[]`, nil},
		{"unsupported writes", "POST", "/v1/monitors", 404, "Resource not found", nil},
		{"storage error redacted", "GET", "/v1/monitors", 500, "Unexpected service error", errors.New("connection details")},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, nil)
			rec := httptest.NewRecorder()
			ServeScopedRead(rec, req, func(ctx context.Context, read func(WorkspaceReader) error) error {
				if test.storeErr != nil {
					return test.storeErr
				}
				return read(testReader{})
			})
			if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.contains) || !json.Valid(rec.Body.Bytes()) {
				t.Fatalf("response = %d %s, want %d with %q", rec.Code, rec.Body, test.status, test.contains)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("private read response can be cached")
			}
			if strings.Contains(rec.Body.String(), "connection details") {
				t.Fatal("leaked storage error")
			}
		})
	}
}
