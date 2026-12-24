package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRadarCacheAndPrivacy(t *testing.T) {
	calls := 0
	h := radarHandler(func(context.Context) ([]radarItem, error) {
		calls++
		return []radarItem{{Slug: catalog[0].slug, Name: catalog[0].label}}, nil
	})
	for range 2 {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", "/v1/radar?workspace=other", nil))
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, catalog[0].url) || strings.Contains(body, catalog[0].id) || !strings.Contains(body, catalog[0].label) {
			t.Fatal("unexpected public fields")
		}
	}
	if calls != 1 {
		t.Fatal("unbounded radar reads")
	}
	w := httptest.NewRecorder()
	radarHandler(func(context.Context) ([]radarItem, error) { return nil, errors.New("confidential") })(w, httptest.NewRequest("GET", "/v1/radar", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "confidential") {
		t.Fatal("database error exposed")
	}
}
