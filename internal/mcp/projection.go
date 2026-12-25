package mcp

import "strings"

// Allowlist output fields independently from REST. In particular, never send
// target URLs, heartbeat paths, free-form errors or incident messages to models.
var safeFields = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields("id freshness enrollmentState config dockerFreshness checksFreshness dockerObservedAt checksObservedAt dockerAgeSeconds dockerComplete dockerLimit checksComplete checksIssue dockerIssue slug name selfServe type status state intervalSeconds visibility paused checkedAt createdAt items monitors servers slots since observed until width total passing average min max p95 p99 buckets slot latency time count sums peaks title impact opened resolved componentId monitorId automatic updates theme enabled published cpu memory memoryUsed disk diskUsed rx tx uptime os cores containers checks health up docker subscription event created environment commit") {
		m[k] = true
	}
	return m
}()

func sanitized(v any) any {
	switch x := v.(type) {
	case object:
		for k, val := range x {
			if !safeFields[k] {
				delete(x, k)
			} else {
				x[k] = sanitized(val)
			}
		}
	case []any:
		for _, val := range x {
			sanitized(val)
		}
	}
	return v
}
func states(data object) object {
	counts := object{}
	items, _ := data["items"].([]any)
	for _, row := range items {
		item, _ := row.(object)
		s, _ := item["state"].(string)
		if s == "" {
			s, _ = item["status"].(string)
		}
		if item["freshness"] == "stale" && s != "down" {
			s = "stale"
		}
		n, _ := counts[s].(int)
		counts[s] = n + 1
	}
	return counts
}
func project(name string, data object, id string) object {
	items, _ := data["items"].([]any)
	switch name {
	case "get_incident":
		for _, row := range items {
			item, _ := row.(object)
			if item["id"] == id {
				return sanitized(item).(object)
			}
		}
		return nil
	case "list_servers", "list_private_checks", "list_containers":
		for _, row := range items {
			item, ok := row.(object)
			if !ok {
				return nil
			}
			hist, _ := item["history"].([]any)
			if len(hist) == 0 {
				continue
			}
			sample, _ := hist[len(hist)-1].(object)
			item["time"] = sample["time"]
			services, _ := sample["services"].(object)
			switch name {
			case "list_servers":
				for _, k := range []string{"cpu", "memory", "memoryUsed", "disk", "diskUsed", "os", "uptime"} {
					item[k] = sample[k]
				}
			case "list_private_checks":
				item["checks"] = services["checks"]
				item["checksFreshness"] = quality(item["state"], services["checksComplete"], services["checksIssue"])
				for _, k := range []string{"config", "checksComplete", "checksIssue", "checksObservedAt"} {
					item[k] = services[k]
				}
			case "list_containers":
				item["containers"] = services["containers"]
				item["docker"] = services["docker"]
				item["dockerFreshness"] = quality(item["state"], services["dockerComplete"], services["dockerIssue"])
				if services["docker"] == "off" {
					item["dockerFreshness"] = "off"
				} else if services["docker"] == "stale" {
					item["dockerFreshness"] = "stale"
				}
				for _, k := range []string{"dockerAgeSeconds", "dockerObservedAt", "dockerComplete", "dockerLimit", "dockerIssue"} {
					item[k] = services[k]
				}
			}
		}
	case "get_workspace_health":
		return object{"slug": data["slug"], "name": data["name"], "monitors": data["monitors"], "servers": data["servers"]}
	}
	return sanitized(data).(object)
}

func quality(state, complete, issue any) string {
	switch {
	case state == "offline" || issue == "stale":
		return "stale"
	case complete == true:
		return "fresh"
	case complete == false:
		return "partial"
	default:
		return "unknown"
	}
}
