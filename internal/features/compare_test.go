package features

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func reference(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("../../node_modules/pg"); err != nil {
		t.Skip("install Node dependencies before the differential check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "node", "testdata/node.mjs")
	for _, key := range []string{"PATH", "OVERLINE_GO_TEST_DATABASE_URL", "OVERLINE_DATABASE_CA", "OVERLINE_TICK_SECRET"} {
		cmd.Env = append(cmd.Env, key+"="+os.Getenv(key))
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("Node reference exited: %v", err)
		}
	})
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil {
		t.Fatal("Node reference did not start")
	}
	port, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || port <= 0 || port > 65535 {
		t.Fatal("unexpected Node reference port")
	}
	return "http://127.0.0.1:" + strconv.Itoa(port) + "/v1"
}

// Map generated IDs back to stable names. This still checks that references
// in subsequent responses point to the original row. Only timestamps and
// single-use capabilities differ legitimately between the two workspaces.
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

func TestNodeFeatureParity(t *testing.T) {
	pool := connect(t)
	origin := reference(t)
	fixtures := [2]fixture{{tenant(t, pool, false), map[string]string{}}, {tenant(t, pool, false), map[string]string{}}}
	var b [32]byte
	rand.Read(b[:])
	token := "ovl_" + base64.RawURLEncoding.EncodeToString(b[:])
	digest := sha256.Sum256([]byte(token))
	if _, err := pool.Exec(t.Context(), "UPDATE overline.workspaces SET token_hash=$2 WHERE slug=$1", fixtures[0].slug, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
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
		{"PATCH", "/monitors/$api", `{"target":"https://example.org/health","paused":false}`, 200, ""},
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
		var normalized [2]object
		label := fmt.Sprintf("%d %s %s", i+1, step.method, step.path)
		for j, f := range fixtures {
			path, payload := f.expand(step.path), f.expand(step.payload)
			var res *http.Response
			if j == 0 {
				req, err := http.NewRequestWithContext(t.Context(), step.method, origin+path, strings.NewReader(payload))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+token)
				if payload != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				res, err = client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				res = invoke(t.Context(), pool, f.slug, step.method, path, payload).Result()
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != step.status {
				t.Fatalf("%s implementation %d got %d, want %d", label, j, res.StatusCode, step.status)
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
			normalized[j] = f.normalize(t, value).(object)
		}
		if !reflect.DeepEqual(normalized[0], normalized[1]) {
			t.Fatalf("%s response mismatch", label)
		}
	}
	t.Logf("%d workspace feature cases matched Node", len(steps))
}
