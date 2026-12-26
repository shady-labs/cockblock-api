package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

// Synthetic only: no catalog identities, destinations or database access.
// Dimensions match #68, but this is not its unavailable historical fixture.
func radarFixture(full bool) []postgres.RadarItem {
	if !full {
		return []postgres.RadarItem{}
	}
	items := make([]postgres.RadarItem, 10)
	const stamp int64 = 1800000000000
	for i := range items {
		checked := stamp
		samples := make([]any, 24)
		for j := range samples {
			samples[j] = map[string]any{"time": stamp - int64(23-j)*120000, "state": "operational", "latency": 123}
		}
		windows := make([]any, 4)
		for k, spec := range []struct{ days, slots int }{{1, 24}, {7, 28}, {30, 30}, {90, 90}} {
			buckets := make([]any, spec.slots)
			for slot := range buckets {
				buckets[slot] = map[string]any{"slot": slot, "total": 30, "passing": 30, "latency": 123, "state": "operational"}
			}
			windows[k] = map[string]any{"days": spec.days, "until": stamp, "since": stamp - int64(spec.days)*86400000, "total": spec.slots * 30, "passing": spec.slots * 30, "buckets": buckets}
		}
		sampleJSON, _ := json.Marshal(samples)
		windowJSON, _ := json.Marshal(windows)
		items[i] = postgres.RadarItem{Slug: fmt.Sprintf("synthetic-%02d", i), Name: "Synthetic radar", State: "operational", Period: 120, NextDue: stamp + 120000, Checked: &checked, Samples: sampleJSON, Incidents: json.RawMessage(`null`), Windows: windowJSON}
	}
	return items
}

func BenchmarkRadarEncoder(b *testing.B) {
	for _, full := range []bool{false, true} {
		b.Run(fmt.Sprintf("full=%t", full), func(b *testing.B) {
			body := map[string]any{"items": radarFixture(full), "serverTime": int64(1800000000000)}
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			if err := enc.Encode(body); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(buf.Len()))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				buf.Reset()
				if err := enc.Encode(body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type radarDiscardWriter struct{ header http.Header }

func (w radarDiscardWriter) Header() http.Header         { return w.header }
func (w radarDiscardWriter) WriteHeader(int)             {}
func (w radarDiscardWriter) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkRadarMixed(b *testing.B) {
	items := radarFixture(true)
	for _, every := range []int{1, 100} {
		b.Run(fmt.Sprintf("refreshEvery=%d", every), func(b *testing.B) {
			stamp := time.UnixMilli(1800000000000)
			now := func() time.Time { return stamp }
			read := func(context.Context) ([]postgres.RadarItem, error) { return items, nil }
			h := radarBaselineAt(read, now)
			w := radarDiscardWriter{make(http.Header)}
			r := httptest.NewRequest("GET", "/v1/radar", nil)
			h(w, r)
			i := 0
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if i%every == 0 {
					stamp = stamp.Add(8*time.Second + time.Nanosecond)
				}
				h(w, r)
				i++
			}
		})
	}
}

// Frozen reference from ac3781e, with only its clock injected for equivalent
// expiry. This deliberately does not change the runtime clock or cache. Revisit
// this reference before using these baselines after any runtime handler change.
func radarBaselineAt(read func(context.Context) ([]postgres.RadarItem, error), now func() time.Time) http.HandlerFunc {
	var mu sync.Mutex
	var next time.Time
	var items []postgres.RadarItem
	var err error
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if now().After(next) {
			items, err = read(r.Context())
			next = now().Add(8 * time.Second)
			if err != nil {
				next = now().Add(3 * time.Second)
			}
		}
		data, failed := items, err != nil
		mu.Unlock()
		if failed {
			failure(w, 503, "Radar is temporarily unavailable.")
			return
		}
		apihttp.JSON(w, 200, map[string]any{"items": data, "serverTime": now().UnixMilli()})
	}
}

func TestRadarSyntheticBaselineParity(t *testing.T) {
	for name, items := range map[string][]postgres.RadarItem{
		"nil": nil, "empty": {}, "full": radarFixture(true),
		"escaped-partial": {{Name: "<>&\u2028雪\"", Samples: json.RawMessage(`[{"latency":null}]`)}},
		"encoding-error":  {{Samples: json.RawMessage(`invalid`)}},
	} {
		t.Run(name, func(t *testing.T) {
			read := func(context.Context) ([]postgres.RadarItem, error) { return items, nil }
			actual := httptest.NewRecorder()
			radarHandler(read)(actual, httptest.NewRequest("GET", "/v1/radar?workspace=other", nil))
			var response struct {
				ServerTime int64 `json:"serverTime"`
			}
			if actual.Body.Len() != 0 {
				if err := json.Unmarshal(actual.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
			}
			frozen := httptest.NewRecorder()
			radarBaselineAt(read, func() time.Time { return time.UnixMilli(response.ServerTime) })(frozen, httptest.NewRequest("GET", "/v1/radar", nil))
			if frozen.Code != actual.Code || frozen.Body.String() != actual.Body.String() || !reflect.DeepEqual(frozen.Header(), actual.Header()) {
				t.Fatal("frozen baseline differs from runtime response")
			}
		})
	}
}

// Opt-in bounded serial loopback measurement; no database or load campaign.
func TestRadarHTTPBaseline(t *testing.T) {
	if os.Getenv("RADAR_HTTP_SAMPLE") != "1" {
		t.Skip("set RADAR_HTTP_SAMPLE=1 for bounded synthetic HTTP samples")
	}
	for _, spec := range []struct {
		name          string
		full, refresh bool
	}{{"full-warm", true, false}, {"empty-warm", false, false}, {"full-refresh", true, true}} {
		items := radarFixture(spec.full)
		fixed, err := json.Marshal(map[string]any{"items": items, "serverTime": int64(1800000000000)})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("fixture=%s bytes_with_newline=%d sha256_without_newline=%x", spec.name, len(fixed)+1, sha256.Sum256(fixed))
		for run := 1; run <= 3; run++ {
			var clock atomic.Int64
			clock.Store(1800000000000)
			now := func() time.Time { return time.UnixMilli(clock.Load()) }
			read := func(context.Context) ([]postgres.RadarItem, error) { return items, nil }
			h := radarBaselineAt(read, now)
			server := httptest.NewServer(h)
			client := server.Client()
			request := func() {
				if spec.refresh {
					clock.Add(8001)
				}
				res, err := client.Get(server.URL + "/v1/radar")
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.Copy(io.Discard, res.Body)
				res.Body.Close()
				if err != nil || res.StatusCode != 200 {
					t.Fatalf("response: status=%d error=%v", res.StatusCode, err)
				}
			}
			for range 100 {
				request()
			}
			durations := make([]time.Duration, 3000)
			for i := range durations {
				start := time.Now()
				request()
				durations[i] = time.Since(start)
			}
			server.Close()
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			t.Logf("case=%s run=%d n=%d p50=%s p95=%s max=%s", spec.name, run, len(durations), durations[1499], durations[2849], durations[2999])
		}
	}
}
