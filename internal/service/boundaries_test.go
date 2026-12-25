package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func checkServingRole(t *testing.T, db *postgres.Store) {
	t.Helper()
	ctx := t.Context()
	for _, q := range []string{
		"CREATE TABLE overline.rehearsal (i int)",
		"ALTER TABLE overline.workspaces ADD COLUMN rehearsal int",
		"SELECT name FROM overline_release.applied",
		"SET ROLE overline_migrator",
		"GRANT overline_migrator TO overline_runtime",
	} {
		tx, e := db.Pool().Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		_, e = tx.Exec(ctx, q)
		_ = tx.Rollback(ctx)
		var pg *pgconn.PgError
		if !errors.As(e, &pg) || pg.Code != "42501" {
			t.Fatalf("expected insufficient privilege for %s", q)
		}
	}
	var unsafe bool
	err := db.Pool().QueryRow(ctx, `SELECT current_user <> 'overline_runtime' OR
 EXISTS (SELECT FROM information_schema.role_table_grants WHERE grantee=current_user AND table_schema='overline' AND is_grantable='YES')`).Scan(&unsafe)
	if err != nil || unsafe {
		t.Fatal("unexpected grant options for serving role")
	}
}

func checkEnrollment(t *testing.T, db *postgres.Store, router http.Handler, owner, other, code, expired, foreign string) {
	t.Helper()
	send := func(path, key, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/agent/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	if send("claim", expired, "").Code != 401 {
		t.Fatal("expired install code accepted")
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- send("claim", code, "") }()
	}
	a, b := <-results, <-results
	if a.Code != 200 {
		a, b = b, a
	}
	if a.Code != 200 || b.Code != 401 {
		t.Fatalf("claim race statuses %d %d", a.Code, b.Code)
	}
	token := strings.TrimSpace(a.Body.String())
	sample := `{"os":"linux","kernel":"6","arch":"amd64","cores":8,"uptime":1234,"cpu":40,"memory":9000,"memoryUsed":500,"disk":1024,"diskUsed":123,"rx":1,"tx":1,"services":{"docker":"off","config":"ok","containers":[],"checks":[]}}`
	for _, bad := range []string{
		strings.Replace(sample, "{", `{"security":{"raw":"PRIVATE_MARKER"},`, 1),
		strings.Replace(sample, `"config":"ok"`, `"config":"ok","PRIVATE_MARKER":true`, 1),
		strings.Replace(sample, `"containers":[]`, `"containers":[{"name":"db","health":"none","state":"running","env":"PRIVATE_MARKER"}]`, 1),
		strings.Replace(sample, `"checks":[]`, `"checks":[{"name":"db","type":"tcp","up":true,"latency":1,"target":"PRIVATE_MARKER"}]`, 1),
	} {
		w := send("report", token, bad)
		if w.Code != 400 || strings.Contains(w.Body.String(), "PRIVATE_MARKER") {
			t.Fatal("unexpected field accepted or disclosed")
		}
	}
	if send("report", token, sample).Code != 204 || send("report", token, sample).Code != 429 {
		t.Fatal("report or throttle mismatch")
	}
	var n int
	err := db.Pool().QueryRow(t.Context(), "SELECT jsonb_array_length(history) FROM overline.servers WHERE workspace=$1 AND id=$2", other, foreign).Scan(&n)
	if err != nil || n != 0 {
		t.Fatal("foreign history changed")
	}
	if _, err = db.Pool().Exec(t.Context(), "DELETE FROM overline.servers WHERE workspace=$1", owner); err != nil {
		t.Fatal(err)
	}
	if send("report", token, sample).Code != 401 {
		t.Fatal("removed host still reports")
	}
}
