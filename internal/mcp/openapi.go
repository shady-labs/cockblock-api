package mcp

import (
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"net/http"
	"strings"
)

// The developer API excludes browser, installer, worker and privileged routes.
// Prefix a field with * for required, + for integer and ? for boolean.
var operations = []struct{ method, path, scope, summary, query, body string }{
	{"post", "/v1/authorization/start", "", "Start a five-minute CLI, MCP or machine request. Desktop machines include both port and challenge. Only machine enrollment may propose a public monitorTarget for separate review in the same approval.", "", "*client *access name platform +port challenge monitorTarget"},
	{"post", "/v1/authorization/poll", "", "Exchange a grant once or track machine enrollment", "", "*client *id *verifier progress"},
	{"get", "/health", "", "Check API and worker", "", ""},
	{"get", "/v1/radar", "", "Read the public feed", "", ""},
	{"get", "/v1/workspace", "workspace", "Verify current workspace", "", ""},
	{"get", "/v1/monitors", "monitors", "List monitors", "+recentChecks", ""},
	{"post", "/v1/monitors", "monitors", "Create HTTP, TCP or heartbeat monitor. HTTP and TCP require target. HTTP region defaults to iad1. Use only advertised remoteRegions with interval ≥300s and timeout ≤8s.", "", "*name *type target region +intervalSeconds +timeoutSeconds +failureThreshold +slowMs ?published ?paused"},
	{"get", "/v1/monitors/{id}", "monitors", "Get monitor", "", ""},
	{"patch", "/v1/monitors/{id}", "monitors", "Edit monitor. Changing target clears checks and server links and requires the current expectedTarget and replaceTarget=true. An open automatic incident blocks replacement.", "", "name target region expectedTarget ?replaceTarget +intervalSeconds +timeoutSeconds +failureThreshold +slowMs ?published ?paused"},
	{"post", "/v1/monitors/{id}/check", "monitors", "Queue a local check. Remote locations are scheduled only.", "", ""},
	{"get", "/v1/monitors/{id}/checks", "monitors", "Read checks", "+limit +before", ""},
	{"get", "/v1/monitors/{id}/analytics", "monitors", "Read analytics", "*range", ""},
	{"get", "/v1/servers", "servers", "Read server inventory and recent samples", "", ""},
	{"get", "/v1/servers/{id}/history", "servers", "Read server metrics", "*range", ""},
	{"get", "/v1/status-page", "status", "Read publication settings", "", ""},
	{"patch", "/v1/status-page", "status", "Update publication settings", "", "title description theme ?enabled"},
	{"get", "/v1/status-page/components", "status", "Read components", "", ""},
	{"post", "/v1/status-page/components", "status", "Create component", "", "*name state"},
	{"patch", "/v1/status-page/components/{id}", "status", "Change component", "", "name state"},
	{"get", "/v1/incidents", "incidents", "Read recent incidents", "?published", ""},
	{"post", "/v1/incidents", "incidents", "Create incident", "", "*title *message *state *impact ?published monitorId componentId"},
	{"post", "/v1/incidents/{id}/updates", "incidents", "Post update", "", "*message *state"},
	{"get", "/v1/webhooks", "alerts", "List webhook rules", "", ""},
	{"post", "/v1/webhooks", "alerts", "Create webhook", "", "*name *url event monitorId"},
	{"patch", "/v1/webhooks/{id}", "alerts", "Set webhook state", "", "*?enabled"},
	{"post", "/v1/webhooks/{id}/test", "alerts", "Queue test notification", "", ""},
	{"get", "/v1/deliveries", "alerts", "Read delivery results", "", ""},
	{"get", "/v1/deployments", "deployments", "Read deployments", "", ""},
	{"post", "/v1/deployments", "deployments", "Record deploy at current server time", "", "*environment *commit"},
}

func field(s string) (string, object) {
	t := "string"
	if strings.Contains(s, "+") {
		t = "integer"
	} else if strings.Contains(s, "?") {
		t = "boolean"
	}
	name := strings.TrimLeft(s, "*+?")
	schema := object{"type": t}
	switch name {
	case "port":
		schema["minimum"], schema["maximum"] = 1024, 65535
	case "challenge":
		schema["pattern"] = "^[a-zA-Z0-9_-]{43}$"
	case "progress":
		schema["enum"] = []string{"running", "failed"}
	case "range":
		schema["enum"] = spans
	case "commit":
		schema["pattern"] = "^[0-9a-fA-F]{6,64}$"
	case "theme":
		schema["enum"] = []string{"light", "graphite"}
	case "impact":
		schema["enum"] = []string{"minor", "major", "maintenance"}
	case "type":
		schema["enum"] = []string{"tcp", "http", "heartbeat"}
	}
	return name, schema
}
func specification() object {
	paths := object{}
	for _, o := range operations {
		methods, ok := paths[o.path].(object)
		if !ok {
			methods = object{}
			paths[o.path] = methods
		}
		op := object{"summary": o.summary, "responses": object{"2XX": object{"description": "Successful operation", "content": object{"application/json": object{"schema": object{"type": "object"}}}}, "default": object{"description": "Request rejected or unavailable"}}}
		methods[o.method] = op
		switch o.scope {
		case "":
			op["security"] = []object{}
		case "workspace":
		default:
			suffix := ":read"
			if o.method != "get" {
				suffix = ":write"
			}
			op["x-required-scope"] = o.scope + suffix
		}
		params := []object{}
		if strings.Contains(o.path, "{id}") {
			params = append(params, object{"name": "id", "in": "path", "required": true, "schema": object{"type": "string"}})
		}
		for _, q := range strings.Fields(o.query) {
			k, v := field(q)
			if k == "range" && o.scope == "servers" {
				v["enum"] = append([]string{"1m", "5m", "10m", "15m"}, spans...)
			}
			params = append(params, object{"name": k, "in": "query", "required": strings.HasPrefix(q, "*"), "schema": v})
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if o.body != "" {
			props := object{}
			schema := object{"type": "object", "properties": props}
			required := []string{}
			for _, f := range strings.Fields(o.body) {
				k, v := field(f)
				props[k] = v
				if strings.HasPrefix(f, "*") {
					required = append(required, k)
				}
			}
			if len(required) > 0 {
				schema["required"] = required
			}
			op["requestBody"] = object{"required": true, "content": object{"application/json": object{"schema": schema}}}
		}
	}
	return object{"openapi": "3.1.0", "info": object{"title": "down bad developer API", "version": "1.0.0", "description": "Use a scoped developer key. Times are Unix milliseconds. Writes require independent opt-in scopes. Browser admin, agent and legacy-only operations are excluded."}, "servers": []object{{"url": "https://cockblock.vercel.app"}}, "paths": paths, "security": []object{{"developerKey": []string{}}}, "components": object{"securitySchemes": object{"developerKey": object{"type": "http", "scheme": "bearer"}}}}
}
func OpenAPI(w http.ResponseWriter, r *http.Request) { apihttp.JSON(w, 200, specification()) }
