package service

import (
	"context"
	"errors"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRadarCacheAndPrivacy(t *testing.T) {
	calls := 0
	h := radarHandler(func(context.Context) ([]postgres.RadarItem, error) {
		calls++
		return []postgres.RadarItem{{Slug: "example", Name: "Example"}}, nil
	})
	for range 2 {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/v1/radar?workspace=other", nil))
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, `"target"`) || strings.Contains(body, `"id"`) || !strings.Contains(body, "Example") || !strings.Contains(body, `"serverTime":`) || !strings.Contains(body, `"nextDue":`) {
			t.Fatal("unexpected public fields")
		}
	}
	if calls != 1 {
		t.Fatal("unbounded radar reads")
	}
	w := httptest.NewRecorder()
	radarHandler(func(context.Context) ([]postgres.RadarItem, error) { return nil, errors.New("confidential") })(w, httptest.NewRequest("GET", "/v1/radar", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "confidential") {
		t.Fatal("database error exposed")
	}
}
