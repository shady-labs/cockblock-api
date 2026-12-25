// Package agents handles server enrollment, report collection and the dashboard inventory.
package agents

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/features"
)

type object = map[string]any
type validator struct{ err error }

func (v *validator) fail(message string) {
	if v.err == nil {
		v.err = &features.Error{Status: 400, Message: message}
	}
}
func (v *validator) text(value any, field string, max int) string {
	s, e := features.Text(value, field, max, false)
	if e != nil {
		v.fail(e.Message)
	}
	return s
}
func (v *validator) choice(value any, field string, allowed ...string) string {
	s, _ := value.(string)
	if !slices.Contains(allowed, s) {
		v.fail(field + " must be one of " + strings.Join(allowed, ", ") + ".")
	}
	return s
}
func (v *validator) integer(value any, field string, min, max int64) int64 {
	x, ok := value.(float64)
	if !ok || math.Trunc(x) != x || x < float64(min) || x > float64(max) {
		v.fail(fmt.Sprintf("%s must be an integer between %d and %d.", field, min, max))
		return 0
	}
	return int64(x)
}

// Do not echo an unknown key. A sender may have placed private data in it.
func (v *validator) fields(data object, allowed ...string) {
	for key := range data {
		if !slices.Contains(allowed, key) {
			v.fail("Unsupported report field.")
			return
		}
	}
}
func (v *validator) services(value any) object {
	raw, _ := value.(object)
	v.fields(raw, "docker", "config", "containers", "checks", "dockerAgeSeconds", "dockerLimit", "dockerIssue", "checksIssue", "checksComplete", "dockerComplete")
	containers, ok := raw["containers"].([]any)
	checks, valid := raw["checks"].([]any)
	if !ok || !valid || len(containers) > 50 || len(checks) > 8 {
		v.fail("Invalid agent services.")
		return nil
	}
	result := object{"docker": v.choice(raw["docker"], "docker", "off", "ok", "limited", "stale", "invalid"),
		"config": v.choice(raw["config"], "config", "ok", "invalid")}
	for _, k := range []string{"dockerIssue", "checksIssue"} {
		if value, ok := raw[k]; ok {
			result[k] = v.choice(value, k, "none", "permission", "unavailable", "stale", "limited", "invalid")
		}
	}
	for _, k := range []string{"dockerComplete", "checksComplete"} {
		if value, ok := raw[k]; ok {
			b, ok := value.(bool)
			if !ok {
				v.fail("Expected boolean completeness.")
			}
			result[k] = b
		}
	}
	if x, ok := raw["dockerAgeSeconds"]; ok {
		result["dockerAgeSeconds"] = v.integer(x, "dockerAgeSeconds", 0, 315360000)
	}
	if x, ok := raw["dockerLimit"]; ok {
		result["dockerLimit"] = v.integer(x, "dockerLimit", 1, 50)
	}
	if age, ok := result["dockerAgeSeconds"].(int64); ok && age > 150 && (result["docker"] == "ok" || result["docker"] == "limited") {
		result["docker"] = "stale"
		result["dockerIssue"] = "stale"
	}
	if result["docker"] != "ok" || (result["dockerIssue"] != nil && result["dockerIssue"] != "none") {
		result["dockerComplete"] = false
	}
	if result["config"] != "ok" || (result["checksIssue"] != nil && result["checksIssue"] != "none") {
		result["checksComplete"] = false
	}
	inventory := make([]object, len(containers))
	for i, entry := range containers {
		c, _ := entry.(object)
		v.fields(c, "name", "state", "health")
		inventory[i] = object{"name": v.text(c["name"], "container name", 128), "state": v.text(c["state"], "container state", 24), "health": v.choice(c["health"], "health", "healthy", "unhealthy", "starting", "none")}
	}
	results := make([]object, len(checks))
	for i, entry := range checks {
		c, _ := entry.(object)
		v.fields(c, "name", "type", "up", "latency", "code")
		name := v.text(c["name"], "check name", 48)
		typ := v.choice(c["type"], "protocol", "http", "https", "tcp")
		up, ok := c["up"].(bool)
		if !ok {
			v.fail("up must be a boolean.")
		}
		code := c["code"]
		if code == nil {
			code = float64(0)
		}
		results[i] = object{"name": name, "type": typ, "up": up, "latency": v.integer(c["latency"], "latency", 0, 60000), "code": v.integer(code, "code", 0, 999)}
	}
	result["containers"], result["checks"] = inventory, results
	return result
}

// Construct a fresh allowlisted sample. Client-supplied timestamps and unknown
// fields (in particular private URLs and credentials) must never be stored.
func sample(b object) (object, error) {
	const safe = 1<<53 - 1
	v := validator{}
	v.fields(b, "os", "services", "cpu", "memory", "memoryUsed", "disk", "diskUsed", "rx", "tx", "uptime", "cores", "kernel", "arch")
	os := b["os"]
	if os == nil {
		os = "linux"
	}
	result := object{"os": v.choice(os, "os", "linux", "darwin", "windows"), "kernel": v.text(b["kernel"], "kernel", 120), "arch": v.text(b["arch"], "arch", 32),
		"cores": v.integer(b["cores"], "cores", 1, 65536), "uptime": v.integer(b["uptime"], "uptime", 0, safe), "cpu": v.integer(b["cpu"], "cpu", 0, 100)}
	for _, key := range []string{"memory", "disk"} {
		total := v.integer(b[key], key, 1, safe)
		result[key] = total
		result[key+"Used"] = v.integer(b[key+"Used"], key+"Used", 0, total)
	}
	for _, key := range []string{"rx", "tx"} {
		result[key] = v.integer(b[key], key, 0, safe)
	}
	if x, ok := b["services"]; ok {
		result["services"] = v.services(x)
	}
	if v.err != nil {
		return nil, v.err
	}
	return result, nil
}
