package worker

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/network"
)

func TestProbeCadence(t *testing.T) {
	for _, kind := range []string{"http", "tcp"} {
		m := monitor{Kind: kind, Period: 60, Due: 100000}
		for _, tc := range []struct{ finished, want int64 }{
			{100321, 160000}, {160876, 220000}, {249999, 280000}, {400000, 460000}, {460001, 520000},
		} {
			_, _, due, _ := m.next(network.Result{State: "operational"}, tc.finished)
			if due != tc.want {
				t.Fatalf("%s finished %d: got %d want %d", kind, tc.finished, due, tc.want)
			}
			m.Due = due
		}
	}
}

func TestHeartbeatAndStateTransitions(t *testing.T) {
	m := monitor{Kind: "heartbeat", Period: 30, Timeout: 8, Created: 5000, Threshold: 2, State: "pending"}
	now := int64(43000)
	read := func() network.Result { return probe(context.Background(), m, time.UnixMilli(now)) }
	if r := read(); r.State != "pending" || r.Latency != nil || r.Detail != "Waiting for a heartbeat" {
		t.Fatal(r)
	}
	if _, _, due, _ := m.next(read(), now); due != now+1 {
		t.Fatal(due)
	}
	now++
	if r := read(); r.State != "down" || r.Detail != "Heartbeat missed" {
		t.Fatal(r)
	}
	state, failures, due, event := m.next(read(), now)
	if state != "pending" || failures != 1 || event != "" || due != now+30000 {
		t.Fatal(state, failures, due, event)
	}
	m.Failures = 1
	state, failures, _, event = m.next(read(), now)
	if state != "down" || failures != 2 || event != "down" {
		t.Fatal(state, failures, event)
	}
	m.State, m.Failures = state, failures
	if _, _, _, event := m.next(read(), now); event != "" {
		t.Fatal("duplicate down")
	}
	beat := now
	m.Heartbeat = &beat
	if r := read(); r.State != "operational" || r.Detail != "Heartbeat received" {
		t.Fatal(r)
	}
	for _, result := range []network.Result{read(), {State: "degraded"}} {
		if _, failures, _, event := m.next(result, now); failures != 0 || event != "recovery" {
			t.Fatal(failures, event)
		}
	}
}

func TestIssues(t *testing.T) {
	got, err := Issues([]byte(`{"cpu":90,"memory":10,"memoryUsed":9,"disk":10,"diskUsed":9,
 "services":{"docker":"ok","config":"invalid","checks":[{"name":"private","up":false}],
 "containers":[{"name":"db","state":"running","health":"unhealthy"},{"name":"api","state":"dead"}]}}`))
	want := []string{"CPU ≥ 90%", "Check failed · private", "Container · api · dead", "Container · db · unhealthy", "Disk ≥ 90%", "Invalid check configuration", "Memory ≥ 90%"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	got, err = Issues([]byte(`{"services":{"docker":"stale","config":"ok","containers":[{"name":"db","state":"dead"}]}}`))
	if err != nil || !slices.Equal(got, []string{"Docker snapshot unavailable"}) {
		t.Fatalf("%v %v", got, err)
	}
}
