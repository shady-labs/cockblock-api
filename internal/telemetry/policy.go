// Package telemetry specifies consent for future optional security summaries.
// No route enables these sources. Keep one state per workspace, asset and source.
// Callers must resolve the actor and membership before evaluating the policy.
package telemetry

import (
	"errors"
	"time"
)

type Source string

const (
	Host      Source = "host"
	Container Source = "container"
	Identity  Source = "identity"
)

type rule struct {
	field string
	ttl   time.Duration
}

func policy(s Source) (rule, bool) {
	switch s {
	case Host:
		return rule{"configurationChanged", 7 * 24 * time.Hour}, true
	case Container:
		return rule{"isolationChanged", 7 * 24 * time.Hour}, true
	case Identity:
		return rule{"permissionChanged", 24 * time.Hour}, true
	}
	return rule{}, false
}

// Event contains only bounded decisions. Never record the untrusted input.
type Event struct {
	Source   Source
	Decision string
	At       time.Time
}
type State struct {
	source  Source
	active  bool
	changed bool
	expires time.Time
}

var denied = errors.New("optional telemetry denied")

// Transition returns the decision to persist in the scoped audit trail.
// Repeated consent is idempotent. Disconnection requires fresh consent.
func (s *State) Transition(source Source, action string, owner bool, now time.Time) (Event, error) {
	e := Event{Decision: "denied", At: now}
	if _, known := policy(source); !known {
		return e, denied
	}
	e.Source = source
	if !owner || (s.source != "" && s.source != source) {
		return e, denied
	}
	switch action {
	case "enable":
		s.source = source
		s.active = true
	case "disable", "delete", "disconnect":
		*s = State{source: source}
	default:
		return e, denied
	}
	e.Decision = action
	return e, nil
}

// Record accepts a single boolean from an already bound collector.
func (s *State) Record(source Source, fields map[string]any, now time.Time) (Event, error) {
	e := Event{Decision: "denied", At: now}
	r, known := policy(source)
	if !known {
		return e, denied
	}
	e.Source = source
	value, typed := fields[r.field].(bool)
	if !s.active || source != s.source || !typed || len(fields) != 1 {
		return e, denied
	}
	s.changed = value
	s.expires = now.Add(r.ttl)
	e.Decision = "accepted"
	return e, nil
}

// Summary is the only export projection. A missing observation is unknown.
func (s *State) Summary(owner bool, now time.Time) map[string]bool {
	if !s.expires.After(now) {
		s.changed = false
		s.expires = time.Time{}
		return nil
	}
	if !owner || !s.active {
		return nil
	}
	r, ok := policy(s.source)
	if !ok {
		return nil
	}
	return map[string]bool{r.field: s.changed}
}
