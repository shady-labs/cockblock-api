package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestProbe(t *testing.T) {
	for _, scenario := range []string{"pass", "failure", "wrong-workspace"} {
		t.Run(scenario, func(t *testing.T) {
			var changes []string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := r.URL.Path
				if strings.HasPrefix(path, "/v1/") != (r.Header.Get("Authorization") == "Bearer fixture") {
					t.Error("credential scope")
				}
				if r.Method != "GET" {
					changes = append(changes, r.Method+" "+path)
				}
				data := `{}`
				switch r.Method + " " + path {
				case "GET /v1/workspace":
					if scenario != "wrong-workspace" {
						data = `{"slug":"deployment-check"}`
					}
				case "GET /health":
					data = `{"worker":"online"}`
				case "POST /v1/monitors":
					w.WriteHeader(201)
					data = `{"id":"check"}`
					if len(changes) == 2 {
						data = `{"id":"beat","heartbeatPath":"/heartbeat/` + strings.Repeat("a", 43) + `"}`
					}
				case "POST /v1/webhooks":
					w.WriteHeader(201)
					data = `{"id":"hook"}`
				case "POST /v1/webhooks/hook/test":
					w.WriteHeader(202)
					data = `{"deliveryId":"job"}`
				case "GET /v1/deliveries":
					data = `{"items":[{"id":"job","state":"delivered"}]}`
				case "GET /v1/monitors/check", "GET /v1/monitors/beat":
					data = `{"status":"operational"}`
				case "GET /status/deployment-check/data":
					if scenario == "pass" {
						data = `{"components":[{"id":"check","state":"operational"}]}`
					}
				default:
					if r.Method == "DELETE" {
						w.WriteHeader(204)
						return
					}
				}
				fmt.Fprint(w, data)
			}))
			defer server.Close()
			err := (probe{server.URL, "fixture", server.Client()}).verify()
			if (err == nil) != (scenario == "pass") {
				t.Fatal(scenario, err)
			}
			if scenario == "wrong-workspace" {
				if len(changes) > 0 {
					t.Fatal("unexpected writes")
				}
				return
			}
			if len(changes) != 9 || !reflect.DeepEqual(changes[5:], []string{"PATCH /v1/status-page", "DELETE /v1/webhooks/hook", "DELETE /v1/monitors/beat", "DELETE /v1/monitors/check"}) {
				t.Fatal(changes)
			}
		})
	}
}
