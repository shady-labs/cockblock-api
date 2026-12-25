package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

func TestBuildContext(t *testing.T) {
	env := map[string]string{"VERCEL_ENV": "production", "VERCEL_GIT_PROVIDER": "github", "VERCEL_GIT_REPO_OWNER": "shady-labs", "VERCEL_GIT_REPO_SLUG": "downbad-infra", "VERCEL_GIT_COMMIT_REF": "master", "VERCEL_GIT_COMMIT_SHA": strings.Repeat("a", 40), "SUPABASE_PROJECT_REF": "demo", "OVERLINE_DATABASE_CA": "ca", "SUPABASE_MIGRATION_URL": "postgresql://overline_migrator.demo:example@aws-0-us-east-1.pooler.supabase.com:5432/postgres"}
	get := func(k string) string { return env[k] }
	if ok, e := gate(get); !ok || e != nil {
		t.Fatal("valid release refused")
	}
	for key, invalid := range map[string]string{
		"VERCEL_GIT_REPO_SLUG":  "cockblock-api",
		"VERCEL_GIT_REPO_OWNER": "other-owner",
		"VERCEL_GIT_COMMIT_REF": "feature",
		"VERCEL_GIT_PROVIDER":   "gitlab",
		"VERCEL_GIT_COMMIT_SHA": "invalid",
	} {
		old := env[key]
		env[key] = invalid
		if ok, err := gate(get); ok || err == nil {
			t.Errorf("accepted unexpected production source for %s", key)
		}
		env[key] = old
	}
	for key, old := range env {
		env[key] = ""
		if ok, e := gate(get); ok || e == nil {
			t.Error(key)
		}
		env[key] = old
	}
	for _, change := range [][2]string{{"5432", "6543"}, {"postgres", "http"}, {"overline_migrator", "postgres"}, {"demo", "other"}, {".com:", ".com.attacker.test:"}, {"/postgres", "/postgres?sslmode=disable"}} {
		raw := env["SUPABASE_MIGRATION_URL"]
		env["SUPABASE_MIGRATION_URL"] = strings.ReplaceAll(raw, change[0], change[1])
		if ok, e := gate(get); ok || e == nil {
			t.Error(change)
		}
		env["SUPABASE_MIGRATION_URL"] = raw
	}
	env["VERCEL_ENV"] = "preview"
	if ok, e := gate(get); ok || e != nil {
		t.Fatal("preview may only validate")
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "migrations"), os.DirFS("../../supabase/migrations")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../supabase/baseline.sha256")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "baseline.sha256"), data, 0600); err != nil {
		t.Fatal(err)
	}
	files, e := load(dir)
	if e != nil {
		t.Fatal(e)
	}
	invalid := fmt.Sprintf("%03d_bad.sql", len(files)+1)
	for _, c := range []struct{ name, sql string }{{"999_gap.sql", "select 1"}, {invalid, " "}, {invalid, "select 1; COMMIT;"}, {files[0].name, "select 1"}} {
		path := filepath.Join(dir, "migrations", c.name)
		if err := os.WriteFile(path, []byte(c.sql), 0600); err != nil {
			t.Fatal(err)
		}
		if _, e := load(dir); e == nil {
			t.Fatal(c.name)
		}
		os.Remove(path)
	}
}

func TestLedger(t *testing.T) {
	raw := os.Getenv("TEST_MIGRATOR_URL")
	if raw == "" {
		t.Skip("requires dedicated local migration database")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/cockblock_go_test") || u.RawQuery != "" || u.User.Username() != "overline_migrator" {
		t.Fatal("expected local test migrator")
	}
	ctx := t.Context()
	db, err := postgres.Open(ctx, raw, os.Getenv("OVERLINE_DATABASE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	files, err := load("../../supabase")
	if err != nil {
		t.Fatal(err)
	}
	if _, e := migrate(ctx, db, files); e != nil {
		t.Fatal(e)
	}
	if names, e := migrate(ctx, db, files); e != nil || len(names) != 0 {
		t.Fatal("non-idempotent migrations", e)
	}
	next := len(files)
	fixture := fmt.Sprintf("%03d_fixture.sql", next+1)
	defer func() {
		if _, e := db.Pool().Exec(ctx, "DELETE FROM overline_release.applied WHERE name='"+fixture+"'; DROP TABLE IF EXISTS overline_release.fixture"); e != nil {
			t.Error(e)
		}
	}()
	files = append(files, migration{fixture, "CREATE TABLE overline_release.fixture(i int); INSERT INTO overline_release.fixture VALUES (1)", "hash"})
	if _, e := migrate(ctx, db, append(files, migration{fmt.Sprintf("%03d_fail.sql", next+2), "SELECT 1/0", "fail"})); e == nil {
		t.Fatal("expected rollback")
	}
	for _, n := range []int{1, 0} {
		names, e := migrate(ctx, db, files)
		if e != nil || len(names) != n {
			t.Fatal("rollback or idempotence", e)
		}
	}
	files[next].hash = "altered"
	if _, e := migrate(ctx, db, files); e == nil {
		t.Fatal("accepted modified history")
	}
	if _, e := migrate(ctx, db, files[:next]); e == nil {
		t.Fatal("accepted missing history")
	}
}
