package outbox

import (
	"testing"
	"time"
)

func TestCompletionMatchesExistingQueuePolicy(t *testing.T) {
	now := time.Unix(100, 0)
	for _, test := range []struct {
		event string
		prior int
		ok    bool
		state string
		delay time.Duration
	}{
		{"down", 0, true, "delivered", 30 * time.Second},
		{"down", 0, false, "queued", 30 * time.Second},
		{"recovery", 2, false, "queued", 120 * time.Second},
		{"recovery", 3, false, "failed", 240 * time.Second},
		{"test", 0, false, "failed", 30 * time.Second},
	} {
		got := completion(Delivery{Event: test.event, Attempts: test.prior}, Result{OK: test.ok, Detail: "result"}, now)
		if got.State != test.state || got.Attempts != test.prior+1 || !got.Due.Equal(now.Add(test.delay)) || got.Detail != "result" {
			t.Errorf("completion(%+v) = %+v", test, got)
		}
	}
}
