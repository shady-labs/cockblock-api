package features

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shady-labs/cockblock-api/internal/network"
	"github.com/shady-labs/cockblock-api/internal/regional"
)

var monitorRoute = regexp.MustCompile(`^/v1/monitors/([a-f0-9-]+)(/check)?$`)

const monitorFields = `id,name,kind AS type,target,region,CASE WHEN paused THEN 'paused' ELSE state END AS status,
 period AS "intervalSeconds",timeout AS "timeoutSeconds",slow AS "slowMs",threshold AS "failureThreshold",
 published,paused,checked AS "checkedAt",created AS "createdAt"`

type limits struct {
	pilot, webhookSignup bool
	monitors, hooks      int
}

// Fetch counts in a separate statement after locking the workspace. This
// lets PostgreSQL see the result of a concurrent create under READ COMMITTED.
func (q *request) limits(lock bool) (limits, error) {
	var l limits
	sql := `SELECT self_serve,webhook_signup,
 COALESCE(monitor_limit,CASE WHEN self_serve THEN 3 ELSE 100 END),
 COALESCE(hook_limit,CASE WHEN self_serve THEN 3 ELSE 25 END)
 FROM overline.workspaces WHERE slug=$1`
	if lock {
		sql += " FOR UPDATE"
	}
	err := q.row(sql).Scan(&l.pilot, &l.webhookSignup, &l.monitors, &l.hooks)
	return l, err
}

func (q *request) checkCapacity(l limits, resource string) error {
	var count int
	var sql string
	switch resource {
	case "monitors":
		sql = "SELECT count(*) FROM overline.monitors WHERE workspace=$1"
	case "subscriptions":
		sql = "SELECT count(*) FROM overline.subscriptions WHERE workspace=$1"
	default:
		return fmt.Errorf("invalid quota resource")
	}
	if err := q.row(sql).Scan(&count); err != nil {
		return err
	}
	if resource == "monitors" && count >= 100 {
		return &Error{409, "This workspace has reached 100 monitors."}
	}
	limit := l.monitors
	if resource == "subscriptions" {
		if count >= 25 {
			return webhookCap
		}
		if !l.webhookSignup {
			return &Error{403, "Webhook creation is disabled."}
		}
		limit = l.hooks
	}
	if count >= limit {
		return &Error{409, fmt.Sprintf("This workspace has reached %d %s.", limit, resource)}
	}
	return nil
}

type settings struct {
	kind, name, region               string
	target                           any
	period, timeout, slow, threshold int
	published, paused                bool
}

func (q *request) monitorSettings(prior object, pilot bool) (settings, error) {
	var v settings
	if prior == nil {
		v.kind = q.choice("type", q.values["type"], "http", "tcp", "heartbeat")
	} else {
		v.kind = prior["type"].(string)
		if requested, ok := q.values["type"]; ok && requested != v.kind {
			q.check(bad("Monitor type cannot change after creation."))
		}
	}
	v.region = regional.Default
	if prior != nil {
		v.region, _ = prior["region"].(string)
	}
	if raw, ok := q.values["region"]; ok {
		if v.kind != "http" {
			q.check(bad("Only HTTP monitors support a check location."))
		}
		next := q.choice("region", raw, "iad1", "bom1", "sin1")
		if next != regional.Default && next != v.region && !slices.Contains(regional.Available(), next) {
			q.check(bad("That check location is unavailable."))
		}
		v.region = next
	}
	switch v.kind {
	case "http":
		v.target = q.endpoint("target", prior["target"])
	case "tcp":
		target := q.text("target", 300, prior["target"])
		if q.err == nil {
			if _, err := network.TCP(target); err != nil {
				q.check(bad(err.Error()))
			}
		}
		// The deployed route validates the trimmed TCP host but returns the raw target.
		v.target = q.get("target", prior["target"])
	case "heartbeat":
		if q.get("target", prior["target"]) != nil {
			q.check(bad("A heartbeat monitor receives a generated URL."))
		}
	}
	minimum, period := 15, 60
	if pilot {
		minimum, period = 120, 120
	} else if os.Getenv("OVERLINE_TICK_SECRET") != "" {
		minimum = 30
	}
	maxTimeout := 45
	if v.region != regional.Default {
		minimum, period, maxTimeout = regional.Interval, regional.Interval, regional.MaxTimeout
	}
	if prior == nil {
		prior = object{"intervalSeconds": period, "timeoutSeconds": 8, "slowMs": 500, "failureThreshold": 2, "published": false, "paused": false}
	}
	v.name = q.text("name", 80, prior["name"])
	v.period = q.integer("intervalSeconds", prior["intervalSeconds"], minimum, 86400)
	v.timeout = q.integer("timeoutSeconds", prior["timeoutSeconds"], 1, maxTimeout)
	v.slow = q.integer("slowMs", prior["slowMs"], 0, 45000)
	v.threshold = q.integer("failureThreshold", prior["failureThreshold"], 1, 10)
	v.published = q.boolean("published", prior["published"])
	v.paused = q.boolean("paused", prior["paused"])
	return v, q.err
}

func (q *request) createMonitor() (result, error) {
	if q.err != nil {
		return result{}, q.err
	}
	l, err := q.limits(true)
	if err != nil {
		return result{}, err
	}
	v, err := q.monitorSettings(nil, l.pilot)
	if err != nil {
		return result{}, err
	}
	if err = q.checkCapacity(l, "monitors"); err != nil {
		return result{}, err
	}
	var hash any
	var token string
	if v.kind == "heartbeat" {
		var secret [32]byte
		rand.Read(secret[:])
		token = base64.RawURLEncoding.EncodeToString(secret[:])
		digest := sha256.Sum256([]byte(token))
		hash = hex.EncodeToString(digest[:])
	}
	item, err := q.one(`INSERT INTO overline.monitors
 (workspace,id,name,kind,target,period,timeout,slow,threshold,published,paused,created,due,heartbeat_hash,region)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12,$13,$14) RETURNING `+monitorFields,
		uuid(), v.name, v.kind, v.target, v.period, v.timeout, v.slow, v.threshold, v.published, v.paused, time.Now().UnixMilli(), hash, v.region)
	if err != nil {
		return result{}, err
	}
	if token != "" {
		item["heartbeatPath"] = "/heartbeat/" + token
	}
	if v.kind != "http" {
		delete(item, "region")
	}
	return result{201, item}, nil
}

func (q *request) monitors() (out result, err error) {
	defer func() {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "one_remote_monitor_per_region" {
			err = &Error{409, "That location is at capacity. Choose another location."}
		}
	}()
	if q.method == "POST" && q.path == "/v1/monitors" {
		return q.createMonitor()
	}
	m := monitorRoute.FindStringSubmatch(q.path)
	if m == nil {
		return result{}, missing
	}
	id := m[1]
	current, err := q.one("SELECT "+monitorFields+" FROM overline.monitors WHERE workspace=$1 AND id=$2 FOR UPDATE", id)
	if err != nil {
		return result{}, err
	}
	now := time.Now().UnixMilli()
	if m[2] == "/check" && q.method == "POST" {
		if current["paused"] == true {
			return result{}, &Error{409, "This monitor is paused."}
		}
		if current["region"] != regional.Default {
			return result{}, &Error{429, "Regional checks run on the scheduled interval only."}
		}
		if checked, ok := current["checkedAt"].(int64); ok {
			l, err := q.limits(false)
			if err != nil {
				return result{}, err
			}
			if l.pilot && now-checked < 120000 {
				return result{}, &Error{429, "Pilot monitors can run every two minutes."}
			}
			if now-checked < 5000 {
				return result{}, &Error{429, "Wait five seconds between manual checks."}
			}
		}
		err = q.changed(`UPDATE overline.monitors SET due=$3,lease=NULL,lease_until=NULL
    WHERE workspace=$1 AND id=$2 AND NOT paused`, id, now)
		return result{202, object{"id": id}}, err
	}
	if m[2] != "" {
		return result{}, missing
	}
	switch q.method {
	case "PATCH":
		l, err := q.limits(false)
		if err != nil {
			return result{}, err
		}
		v, err := q.monitorSettings(current, l.pilot)
		if err != nil {
			return result{}, err
		}
		if current["target"] != v.target {
			if q.values["replaceTarget"] != true || q.values["expectedTarget"] != current["target"] {
				return result{}, &Error{409, "Create a separate monitor to keep history, or review the current target and explicitly send replaceTarget and expectedTarget to discard checks and server links."}
			}
			var active bool
			if err = q.row("SELECT EXISTS(SELECT 1 FROM overline.incidents WHERE workspace=$1 AND monitor=$2 AND automatic AND resolved IS NULL)", id).Scan(&active); err != nil {
				return result{}, err
			}
			if active {
				return result{}, &Error{409, "This monitor has an open automatic incident. Create a separate monitor or wait for recovery."}
			}
			if err = q.exec("UPDATE overline.monitors SET state='pending',failures=0,checked=NULL,coverage_gap=NULL WHERE workspace=$1 AND id=$2", id); err != nil {
				return result{}, err
			}
			// Retire pending messages and breach history for the former target.
			if err = q.exec("DELETE FROM overline.email_state WHERE workspace=$1 AND resource=$2 AND rule IN (SELECT id FROM overline.email_rules WHERE workspace=$1 AND source='monitors')", id); err != nil {
				return result{}, err
			}
			if err = q.exec("UPDATE overline.email_outbox SET state='cancelled',lease=NULL,lease_until=NULL,detail='Target changed' WHERE workspace=$1 AND payload->>'resource'=$2 AND state='queued' AND rule IN (SELECT id FROM overline.email_rules WHERE workspace=$1 AND source='monitors')", id); err != nil {
				return result{}, err
			}
			// A new endpoint must not inherit correlations with the old servers.
			if err = q.exec("DELETE FROM overline.monitor_servers WHERE workspace=$1 AND monitor=$2", id); err != nil {
				return result{}, err
			}
			if err = q.exec("DELETE FROM overline.checks WHERE workspace=$1 AND monitor=$2", id); err != nil {
				return result{}, err
			}

		}
		updated, err := q.one(`UPDATE overline.monitors SET name=$3,target=$4,period=$5,timeout=$6,slow=$7,
   threshold=$8,published=$9,paused=$10,due=CASE WHEN region=$12 AND region<>'iad1' AND target IS NOT DISTINCT FROM $4 THEN due ELSE $11 END,
   coverage_gap=CASE WHEN region=$12 THEN coverage_gap END,region=$12,lease=NULL,lease_until=NULL
   WHERE workspace=$1 AND id=$2 RETURNING `+monitorFields, id, v.name, v.target, v.period, v.timeout, v.slow, v.threshold, v.published, v.paused, now, v.region)
		if v.kind != "http" {
			delete(updated, "region")
		}
		return ok(updated), err
	case "DELETE":
		if err = q.resolveAutomatic(id, "The monitor was deleted.", now); err != nil {
			return result{}, err
		}
		return result{204, nil}, q.changed("DELETE FROM overline.monitors WHERE workspace=$1 AND id=$2", id)
	}
	return result{}, missing
}
