package features

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Map generated IDs back to stable names. This still checks that references
// in subsequent responses point to the original row. Only timestamps and
// single-use capabilities differ legitimately across test runs.
type fixture struct {
	slug string
	ids  map[string]string
}

func (f fixture) expand(v string) string {
	for label, id := range f.ids {
		v = strings.ReplaceAll(v, "$"+label, id)
	}
	return v
}

var dynamicID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var capability = regexp.MustCompile(`^/heartbeat/[a-zA-Z0-9_-]{43}$`)

func (f fixture) normalize(t *testing.T, value any) any {
	t.Helper()
	switch v := value.(type) {
	case object:
		for field, x := range v {
			switch field {
			case "created", "createdAt", "time", "opened", "resolved":
				if x != nil {
					ms, ok := x.(float64)
					if !ok || time.Since(time.UnixMilli(int64(ms))).Abs() > time.Minute {
						t.Fatalf("invalid timestamp for %s", field)
					}
					v[field] = "timestamp"
				}
			case "heartbeatPath":
				path, _ := x.(string)
				if !capability.MatchString(path) {
					t.Fatal("invalid heartbeat capability")
				}
				v[field] = "capability"
			default:
				v[field] = f.normalize(t, x)
			}
		}
	case []any:
		for i, x := range v {
			v[i] = f.normalize(t, x)
		}
	case string:
		if v == f.slug {
			return "workspace"
		}
		if v == "/status/"+f.slug {
			return "/status/workspace"
		}
		for label, id := range f.ids {
			if id == v {
				return "$" + label
			}
		}
	}
	return value
}

func TestFeatureContract(t *testing.T) {
	pool := connect(t)
	f := fixture{tenant(t, pool, false), map[string]string{}}
	var expected []object
	data, err := os.ReadFile("testdata/responses.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &expected); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		method, path, payload string
		status                int
		save                  string
	}{
		{"GET", "/status-page", "", 200, ""},
		{"GET", "/incidents", "", 200, ""},
		{"GET", "/webhooks", "", 200, ""},
		{"GET", "/deliveries", "", 200, ""},
		{"GET", "/status-page/components", "", 200, ""},
		{"POST", "/monitors", `{"type":"http","target":"https://User@example.org","name":"A"}`, 400, ""},
		{"POST", "/monitors", `{"type":"http","target":"https://EXAMPLE.org:443","name":" A ","published":true}`, 201, "api"},
		{"POST", "/monitors/$api/check", "", 202, ""},
		{"PATCH", "/monitors/$api", `{"paused":true,"slowMs":0}`, 200, ""},
		{"POST", "/monitors/$api/check", "", 409, ""},
		{"GET", "/monitors/$api/checks?limit=2", "", 200, ""},
		{"GET", "/monitors?recentChecks=3", "", 200, ""},
		{"PATCH", "/monitors/$api", `{"target":"https://example.org/health","expectedTarget":"https://example.org/","replaceTarget":true,"paused":false}`, 200, ""},
		{"POST", "/monitors", `{"type":"heartbeat","name":"Backup"}`, 201, "beat"},
		{"POST", "/monitors", `{"type":"tcp","name":"Database","target":"db.example.org:1234"}`, 201, "tcp"},
		{"PATCH", "/status-page", `{"theme":"light","title":"Status","description":"","enabled":true}`, 200, ""},
		{"POST", "/status-page/components", `{"name":"Checkout"}`, 201, "component"},
		{"PATCH", "/status-page/components/$component", `{"state":"maintenance"}`, 200, ""},
		{"GET", "/status-page/components", "", 200, ""},
		{"POST", "/incidents", `{"monitorId":"$api","componentId":"$component"}`, 400, ""},
		{"POST", "/incidents", `{"componentId":"$component","state":"investigating","message":"Investigating","title":"Checkout","impact":"minor","published":true}`, 201, "manual"},
		{"POST", "/incidents/$manual/updates", `{"state":"resolved","message":"Fixed"}`, 204, ""},
		{"POST", "/incidents", `{"monitorId":"$api","state":"monitoring","message":"Watching","title":"API","impact":"major"}`, 201, "linked"},
		{"GET", "/incidents?published=true", "", 200, ""},
		{"GET", "/incidents", "", 200, ""},
		{"DELETE", "/status-page/components/$component", "", 204, ""},
		{"GET", "/incidents", "", 200, ""},
		{"POST", "/webhooks", `{"name":"Test","monitorId":"$api","url":"https://example.org/webhook"}`, 201, "hook"},
		{"GET", "/webhooks", "", 200, ""},
		{"GET", "/webhooks/$hook", "", 404, ""},
		{"GET", "/webhooks/$hook/test", "", 404, ""},
		{"POST", "/webhooks/$hook/test", "", 202, "delivery"},
		{"POST", "/webhooks/$hook/test", "", 429, ""},
		{"PATCH", "/webhooks/$hook", `{"enabled":false}`, 200, ""},
		{"GET", "/deliveries", "", 200, ""},
		{"DELETE", "/webhooks/$hook", "", 204, ""},
		{"DELETE", "/monitors/$api", "", 204, ""},
		{"GET", "/incidents", "", 200, ""},
		{"DELETE", "/monitors/$api", "", 404, ""},
	}
	for i, step := range steps {
		label := fmt.Sprintf("%d %s %s", i+1, step.method, step.path)
		path, payload := f.expand(step.path), f.expand(step.payload)
		res := invoke(t.Context(), pool, f.slug, step.method, path, payload).Result()
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != step.status {
			t.Fatalf("%s got %d, want %d", label, res.StatusCode, step.status)
		}
		if step.status == 204 {
			if len(body) != 0 {
				t.Fatalf("%s unexpected body", label)
			}
			continue
		}
		var value object
		if err = json.Unmarshal(body, &value); err != nil {
			t.Fatalf("%s invalid JSON", label)
		}
		if step.save != "" {
			key := "id"
			if step.save == "delivery" {
				key = "deliveryId"
			}
			id, _ := value[key].(string)
			if !dynamicID.MatchString(id) {
				t.Fatalf("%s invalid identifier", label)
			}
			f.ids[step.save] = id
		}
		if len(expected) == 0 || !reflect.DeepEqual(f.normalize(t, value), expected[0]) {
			t.Fatalf("%s response contract changed", label)
		}
		expected = expected[1:]
	}
	if len(expected) > 0 {
		t.Fatal("unused response fixtures")
	}
}
