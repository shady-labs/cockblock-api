package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/shady-labs/cockblock-api/internal/postgres"
)

const baseline = 8

type migration struct{ name, sql, hash string }

var filename = regexp.MustCompile("^[0-9]{3}_[a-z0-9_]+[.]sql$")
var wrapper = regexp.MustCompile(`(?im)(^|;)\s*(begin(\s+(work|transaction))?|start\s+transaction|commit|rollback|end\s+transaction)\s*;`)

func load(root string) ([]migration, error) {
	dir := filepath.Join(root, "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []migration
	var frozen []string
	for i, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !filename.MatchString(name) || !strings.HasPrefix(name, fmt.Sprintf("%03d_", i+1)) {
			return nil, errors.New("unexpected migration sequence")
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		sql := string(data)
		if i < baseline {
			frozen = append(frozen, hash+"  supabase/migrations/"+name)
		} else if strings.TrimSpace(sql) == "" || wrapper.MatchString(sql) {
			return nil, errors.New("invalid pending migration")
		}
		files = append(files, migration{name, sql, hash})
	}
	manifest, err := os.ReadFile(filepath.Join(root, "baseline.sha256"))
	if err != nil || len(files) < baseline || strings.TrimSpace(string(manifest)) != strings.Join(frozen, "\n") {
		return nil, errors.New("baseline mismatch")
	}
	return files, nil
}

func gate(get func(string) string) (bool, error) {
	raw := get("SUPABASE_MIGRATION_URL")
	switch get("VERCEL_ENV") {
	case "preview", "development":
		return false, nil
	case "production":
	default:
		if get("VERCEL") == "" && raw == "" {
			return false, nil
		}
		return false, errors.New("missing build context")
	}
	if get("VERCEL_GIT_PROVIDER") != "github" ||
		get("VERCEL_GIT_REPO_OWNER") != "shady-labs" ||
		get("VERCEL_GIT_REPO_SLUG") != "downbad-infra" ||
		get("VERCEL_GIT_COMMIT_REF") != "master" ||
		!regexp.MustCompile("^[a-f0-9]{40}$").MatchString(get("VERCEL_GIT_COMMIT_SHA")) {
		return false, errors.New("unexpected source")
	}
	ref := get("SUPABASE_PROJECT_REF")
	u, err := url.Parse(raw)
	if err != nil || ref == "" || get("OVERLINE_DATABASE_CA") == "" ||
		u.Scheme != "postgresql" || u.Port() != "5432" || u.Path != "/postgres" ||
		!regexp.MustCompile("^[a-z0-9-]+[.]pooler[.]supabase[.]com$").MatchString(u.Hostname()) ||
		u.User.Username() != "overline_migrator."+ref || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false, errors.New("unexpected migration connection")
	}
	if password, _ := u.User.Password(); password == "" {
		return false, errors.New("missing migration password")
	}
	return true, nil
}

// Only files after the manually installed baseline belong in the release ledger.
func migrate(ctx context.Context, db *postgres.Store, files []migration) ([]string, error) {
	tx, err := db.Pool().Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `SET LOCAL lock_timeout='10s';
 SET LOCAL statement_timeout='90s';
 SELECT pg_advisory_xact_lock(736517008);
 SELECT a.owner_since, w.page_theme, w.monitor_limit,
 'overline.app_users'::regclass, 'overline.incident_components'::regclass,
 'overline.servers'::regclass, 'overline.infrastructure_alerts'::regclass,
 'overline.change_admin(text,text,boolean)'::regprocedure
 FROM overline.platform_admins a, overline.workspaces w LIMIT 0`)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT name, hash FROM overline_release.applied ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	next := baseline
	for rows.Next() {
		var name, hash string
		if err := rows.Scan(&name, &hash); err != nil {
			return nil, err
		}
		if next >= len(files) || files[next].name != name || files[next].hash != hash {
			return nil, errors.New("applied history mismatch")
		}
		next++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var applied []string
	for _, file := range files[next:] {
		if _, err := tx.Exec(ctx, file.sql); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO overline_release.applied(name,hash) VALUES($1,$2)", file.name, file.hash); err != nil {
			return nil, err
		}
		applied = append(applied, file.name)
	}
	return applied, tx.Commit(ctx)
}
