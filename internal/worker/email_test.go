package worker

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shady-labs/cockblock-api/internal/emaildelivery"
)

func TestEmailThresholds(t *testing.T) {
	r := emailRule{Source: "servers", Policy: emaildelivery.Settings{CPU: 80, Memory: 50, Disk: 30, Sustain: 1, Cooldown: 5, Recovery: true}}
	var s emailState
	high := sample{Time: 1000, CPU: 80, MemoryUsed: 1, Memory: 2, DiskUsed: 3, Disk: 10}
	if len(s.serverProblems(r, []sample{high}, 62000)) != 0 {
		t.Fatal("single observation considered sustained")
	}
	high.Time = 61000
	issues := s.serverProblems(r, []sample{high}, 62000)
	if len(issues) != 3 {
		t.Fatal("thresholds", issues)
	}
	test := func(when int64, issues []string, want string) {
		t.Helper()
		if event, _ := s.transition(r, issues, when); event != want {
			t.Fatalf("event %q want %q", event, want)
		}
	}
	test(62000, issues, "infrastructure")
	test(65000, issues, "")
	test(70000, nil, "infrastructure_recovery")
	test(80000, issues, "")
	test(81000, nil, "")
	test(100000, issues, "")
	test(362000, issues, "infrastructure")
	test(700000, nil, "infrastructure_recovery")
	high.Time = 800000
	if len(s.serverProblems(r, []sample{high}, 800001)) != 0 {
		t.Fatal("gap should reset timer")
	}
}

func TestEmailMissingTelemetry(t *testing.T) {
	r := emailRule{Source: "servers", Policy: emaildelivery.Settings{Checks: true, Containers: true, Recovery: true}}
	var s emailState
	run := func(raw string, now int64, want string) {
		t.Helper()
		var sampleSet []sample
		if err := json.Unmarshal([]byte(raw), &sampleSet); err != nil {
			t.Fatal(err)
		}
		issues := s.serverProblems(r, sampleSet, now)
		if slices.Contains(issues, "secret") {
			t.Fatal("unexpected label")
		}
		if event, _ := s.transition(r, issues, now); event != want {
			t.Fatalf("event %q want %q for %v", event, want, issues)
		}
	}
	run(`[{"time":1000,"services":{"docker":"ok","config":"ok","containers":[{"name":"secret","state":"dead"}],"checks":[{"name":"secret","up":false}]}}]`, 1000, "infrastructure")
	if !slices.Equal(s.Notified, []string{"Private check failed", "Container unhealthy"}) {
		t.Fatal(s.Notified)
	}
	run(`[{"time":1001}]`, 98000, "")
	run(`[{"time":99000,"services":{"docker":"stale","config":"ok","checksComplete":false}}]`, 99001, "")
	run(`[{"time":100000,"services":{"docker":"ok","config":"ok","checksComplete":true,"dockerComplete":true}}]`, 100001, "")
	run(`[{"time":110000,"services":{"docker":"ok","config":"ok","checksComplete":true,"dockerComplete":true,"containers":[{"name":"secret","state":"running"}],"checks":[{"name":"secret","up":true}]}}]`, 110001, "infrastructure_recovery")
}

func TestEmailTransitions(t *testing.T) {
	f := setup(t)
	f.seed()
	f.exec(`INSERT INTO overline.email_recipients(workspace,id,email,verified,created) VALUES($1,'r','a@example.invalid',true,0),($1,'s','b@example.invalid',true,0),($1,'x','c@example.invalid',false,0)`)
	f.exec(`INSERT INTO overline.servers(workspace,id,name,token_hash,created,history)
 VALUES($1,'a','host',$1,0,'[{"time":1}]'),($1,'b','unrelated',$1||'other',0,'[{"time":1}]')`)
	f.exec(`INSERT INTO overline.email_rules(workspace,id,name,source,server,settings,created)
 VALUES($1,'server','S','servers','a','{"offline":true,"recovery":true}',0),
 ($1,'monitor','M','monitors',NULL,'{"recovery":true}',0)`)
	f.exec(`INSERT INTO overline.email_targets(workspace,rule,recipient) SELECT workspace,id,unnest(ARRAY['r','s','x']) FROM overline.email_rules WHERE workspace=$1`)
	run := func(now int64, want int) {
		t.Helper()
		if err := f.inspectEmail(f.ctx, f.workspace, now); err != nil {
			t.Fatal(err)
		}
		f.count("email_outbox", want)
	}
	run(90001, 0)
	run(90002, 2)
	run(90003, 2)
	f.exec(`UPDATE overline.monitors SET checked=90004,state='down' WHERE workspace=$1`)
	run(90004, 4)
	f.exec(`UPDATE overline.servers SET history='[{"time":91000}]' WHERE workspace=$1`)
	f.exec(`UPDATE overline.monitors SET checked=91000,state='operational' WHERE workspace=$1`)
	run(91000, 8)
	run(92000, 8)
	f.count("email_state", 0)
	var recovered, unverified int
	err := f.pool.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE event IN ('infrastructure_recovery','recovery') AND (payload->>'since')::bigint>0),
 count(*) FILTER (WHERE recipient='x') FROM overline.email_outbox WHERE workspace=$1`, f.workspace).Scan(&recovered, &unverified)
	if err != nil || recovered != 4 || unverified != 0 {
		t.Fatal("incorrect recipients or recovery", err)
	}
	f.count("outbox", 0)
}

func TestDisabledEmail(t *testing.T) {
	t.Setenv("BREVO_API_KEY", "")
	if New(nil).email != nil {
		t.Fatal("unexpected provider")
	}
}

// No real socket: even an unexpected request fails at this process-local
// transport. Like TestScheduledCycle, run only on a dedicated worker database.
type emailCapture chan string

func (c emailCapture) RoundTrip(r *http.Request) (*http.Response, error) {
	var m struct {
		Subject string
		To      []struct{ Email string }
	}
	if r.URL.String() != "https://api.brevo.com/v3/smtp/email" || r.Header.Get("api-key") != "fixture-only" || json.NewDecoder(r.Body).Decode(&m) != nil || len(m.To) != 1 || m.To[0].Email != "fixture@example.invalid" {
		return nil, io.ErrUnexpectedEOF
	}
	select {
	case c <- m.Subject:
	default:
		return nil, io.ErrUnexpectedEOF
	}
	return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(`{"messageId":"fixture"}`))}, nil
}

func TestScheduledEmail(t *testing.T) {
	if os.Getenv("OVERLINE_GO_TEST_WORKER_ONLY") != "1" {
		t.Skip("needs dedicated worker database")
	}
	capture := make(emailCapture, 4)
	original := http.DefaultTransport
	http.DefaultTransport = capture
	defer func() { http.DefaultTransport = original }()
	t.Setenv("VERCEL_ENV", "")
	t.Setenv("OVERLINE_APP_ORIGIN", "https://app.example.invalid")
	t.Setenv("BREVO_SENDER_EMAIL", "sender@example.invalid")
	t.Setenv("BREVO_API_KEY", "fixture-only")
	f := setup(t)
	f.Worker.now = func() time.Time { return f.now }
	f.exec(`INSERT INTO overline.servers(workspace,id,name,token_hash,created,history)
 VALUES($1,'host','vm',$1,0,'[{"time":1}]')`)
	f.exec(`INSERT INTO overline.email_recipients(workspace,id,email,verified,created) VALUES($1,'rc','fixture@example.invalid',true,0)`)
	f.exec(`INSERT INTO overline.email_rules(workspace,id,name,source,settings,created) VALUES($1,'r','Notify','servers','{"offline":true,"recovery":true}',0)`)
	f.exec(`INSERT INTO overline.email_targets(workspace,rule,recipient) VALUES($1,'r','rc')`)
	for i := range 3 {
		if i == 2 {
			f.exec("UPDATE overline.servers SET history=jsonb_build_array(jsonb_build_object('time',$2::bigint)) WHERE workspace=$1", f.now.UnixMilli())
		}
		if err := f.Tick(f.ctx); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(11 * time.Second)
	}
	if len(capture) != 2 || !strings.Contains(<-capture, "needs attention") || !strings.Contains(<-capture, "recovered") {
		t.Fatal("expected one private alert and one recovery")
	}
	var n int
	if err := f.pool.QueryRow(f.ctx, "SELECT count(*) FROM overline.email_outbox WHERE workspace=$1 AND state='accepted'", f.workspace).Scan(&n); err != nil || n != 2 {
		t.Fatal("expected durable acceptance", err)
	}
}
