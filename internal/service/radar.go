package service

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

// One bounded query per warm instance per refresh period, including failures.
func radarHandler(read func(context.Context) ([]postgres.RadarItem, error)) http.HandlerFunc {
	var mu sync.Mutex
	var next time.Time
	var items []postgres.RadarItem
	var err error
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if time.Now().After(next) {
			items, err = read(r.Context())
			next = time.Now().Add(8 * time.Second)
			if err != nil {
				next = time.Now().Add(3 * time.Second)
			}
		}
		data, failed := items, err != nil
		mu.Unlock()
		if failed {
			failure(w, 503, "Radar is temporarily unavailable.")
			return
		}
		apihttp.JSON(w, 200, map[string]any{"items": data, "serverTime": time.Now().UnixMilli()})
	}
}
