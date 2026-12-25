package telemetry

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestConsent(t *testing.T) {
	now := time.Unix(100, 0)
	for _, source := range []Source{Host, Container, Identity} {
		t.Run(string(source), func(t *testing.T) {
			r, _ := policy(source)
			fields := map[string]any{r.field: true}
			for _, stop := range []string{"disable", "delete", "disconnect"} {
				var s State
				var events []Event
				check := func(want string) func(Event, error) {
					return func(e Event, err error) {
						if (err != nil) != (want == "denied") || e.Decision != want || e.At != now || e.Source != source {
							t.Fatalf("unexpected decision for %s", want)
						}
						events = append(events, e)
					}
				}
				check("denied")(s.Record(source, fields, now))
				check("denied")(s.Transition(source, "enable", false, now))
				check("enable")(s.Transition(source, "enable", true, now))
				check("denied")(s.Record(source, map[string]any{r.field: true, "raw": "PRIVATE_MARKER"}, now))
				check("denied")(s.Record(source, map[string]any{r.field: "PRIVATE_MARKER"}, now))
				if s.Summary(true, now) != nil {
					t.Fatal("invalid record persisted")
				}
				other := Host
				if source == Host {
					other = Container
				}
				if _, err := s.Record(other, fields, now); err == nil {
					t.Fatal("cross-source write allowed")
				}
				check("accepted")(s.Record(source, fields, now))
				if s.Summary(false, now) != nil || !reflect.DeepEqual(s.Summary(true, now), map[string]bool{r.field: true}) {
					t.Fatal("reader boundary")
				}
				export, err := json.Marshal([]any{events, s.Summary(true, now)})
				if err != nil || strings.Contains(string(export), "PRIVATE_MARKER") || strings.Contains(string(export), "raw") {
					t.Fatal("unsafe projection")
				}
				if s.Summary(true, now.Add(r.ttl)) != nil || s.changed {
					t.Fatal("expired observation")
				}
				check("accepted")(s.Record(source, fields, now))
				check(stop)(s.Transition(source, stop, true, now))
				check("denied")(s.Record(source, fields, now))
				if s.Summary(true, now) != nil || s.active || s.changed {
					t.Fatal("opt-out did not purge")
				}
			}
		})
	}
	var s State
	if e, err := s.Transition("PRIVATE_MARKER", "enable", true, now); err == nil || e.Source != "" {
		t.Fatal("unknown source accepted or echoed")
	}
}
