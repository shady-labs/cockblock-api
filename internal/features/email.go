package features

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/emaildelivery"
)

const emailPath = "/app/api/email-alerts"

var emailRoute = regexp.MustCompile("^/app/api/email-alerts/(rules|recipients)/([a-f0-9-]{36})(/test)?$")

func ServeEmailAlerts(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, slug string) {
	serveResource(w, r, pool, slug, "email-alerts")
}

func (q *request) emailAlerts() (result, error) {
	if q.slug == "" || q.path != emailPath && !strings.HasPrefix(q.path, emailPath+"/") {
		return result{}, missing
	}
	if q.method == "GET" && q.path == emailPath {
		return q.emailOverview()
	}
	if q.method != "POST" && q.method != "DELETE" && q.method != "PATCH" {
		return result{}, missing
	}
	if q.err != nil {
		return result{}, q.err
	}
	if q.method != "DELETE" && !emaildelivery.Configured() && !(q.method == "PATCH" && q.values["enabled"] == false) {
		return result{}, &Error{503, "Email delivery has not been configured."}
	}
	// Serialize bounds, recipient deletion and destination edits for this workspace.
	var slug string
	if err := q.row("SELECT slug FROM overline.workspaces WHERE slug=$1 FOR NO KEY UPDATE").Scan(&slug); err != nil {
		return result{}, err
	}
	now := time.Now().UnixMilli()
	success := ok(object{"ok": true})
	if q.method == "POST" {
		switch q.path {
		case emailPath + "/recipients":
			return success, q.addRecipient(now)
		case emailPath + "/rules":
			return success, q.addEmailRule(now)
		}
	}
	m := emailRoute.FindStringSubmatch(q.path)
	if m == nil {
		return result{}, missing
	}
	id := m[2]
	if m[1] == "recipients" {
		if q.method != "DELETE" || m[3] != "" {
			return result{}, missing
		}
		var used bool
		if err := q.row("SELECT EXISTS(SELECT FROM overline.email_targets WHERE workspace=$1 AND recipient=$2)", id).Scan(&used); err != nil {
			return result{}, err
		}
		if used {
			return result{}, &Error{409, "Remove the rules using this recipient first."}
		}
		return success, q.changed("DELETE FROM overline.email_recipients WHERE workspace=$1 AND id=$2", id)
	}
	if m[3] != "" {
		if q.method != "POST" {
			return result{}, missing
		}
		return success, q.testEmailRule(id, now)
	}
	switch q.method {
	case "DELETE":
		return success, q.changed("DELETE FROM overline.email_rules WHERE workspace=$1 AND id=$2", id)
	case "PATCH":
		enabled, valid := q.values["enabled"].(bool)
		if !valid || len(q.values) != 1 {
			return result{}, bad("Choose whether this rule is enabled.")
		}
		if err := q.changed("UPDATE overline.email_rules SET enabled=$3 WHERE workspace=$1 AND id=$2", id, enabled); err != nil {
			return result{}, err
		}
		if !enabled {
			if err := q.exec("DELETE FROM overline.email_state WHERE workspace=$1 AND rule=$2", id); err != nil {
				return result{}, err
			}
			return success, q.exec("UPDATE overline.email_outbox SET state='cancelled',lease=NULL,lease_until=NULL,detail='Rule disabled' WHERE workspace=$1 AND rule=$2 AND state='queued'", id)
		}
		return success, nil
	}
	return result{}, missing
}

func (q *request) emailOverview() (result, error) {
	recipients, err := q.all("SELECT id,email,verified,created FROM overline.email_recipients WHERE workspace=$1 ORDER BY created,id")
	if err != nil {
		return result{}, err
	}
	rules, err := q.all(`SELECT r.id,r.name,r.source,coalesce(r.server,r.monitor,'') AS "targetId",r.enabled,r.settings,
 (SELECT jsonb_agg(t.recipient ORDER BY t.recipient) FROM overline.email_targets t WHERE t.workspace=r.workspace AND t.rule=r.id) AS "recipientIds"
 FROM overline.email_rules r WHERE r.workspace=$1 ORDER BY r.created DESC,r.id`)
	if err != nil {
		return result{}, err
	}
	history, err := q.all(`SELECT id,coalesce(rule,'') AS "ruleId",recipient AS "recipientId",event,state,created,attempts,detail
 FROM overline.email_outbox WHERE workspace=$1 ORDER BY created DESC,id LIMIT 100`)
	return ok(object{"configured": emaildelivery.Configured(), "recipients": recipients, "rules": rules, "deliveries": history}), err
}

// Persist short-lived counters separately from removable configuration. Global
// per-address limits use only a digest. No addresses appear in quota keys.
func (q *request) emailLimit(bucket string, now int64, window time.Duration, max int) error {
	if _, err := q.tx.Exec(q.ctx, "DELETE FROM overline.email_limits WHERE started<$1", now-time.Hour.Milliseconds()); err != nil {
		return err
	}
	var used int
	err := q.row(`INSERT INTO overline.email_limits AS l(bucket,started,used)
 VALUES(CASE WHEN $2::text LIKE 'inbox:%' THEN $2 ELSE $1||':'||$2 END,$3,1)
 ON CONFLICT (bucket) DO UPDATE SET started=CASE WHEN l.started<=$4 THEN $3 ELSE l.started END,
 used=CASE WHEN l.started<=$4 THEN 1 ELSE l.used+1 END RETURNING used`, bucket, now, now-window.Milliseconds()).Scan(&used)
	if err != nil {
		return err
	}
	if used > max {
		return &Error{429, "Too many email requests. Wait before trying again."}
	}
	return nil
}

func (q *request) addRecipient(now int64) error {
	raw, _ := q.values["email"].(string)
	address := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(address)
	_, domain, _ := strings.Cut(address, "@")
	if len(q.values) != 1 || err != nil || parsed.Address != address || len(address) > 254 || !strings.Contains(domain, ".") || strings.ContainsAny(address, "\r\n\x00") || strings.IndexFunc(address, func(c rune) bool { return c > 126 || c < 33 }) >= 0 {
		return bad("Enter one valid email address.")
	}
	var total int
	var verified bool
	if err := q.row("SELECT count(*),coalesce(bool_or(email=$2 AND verified),false) FROM overline.email_recipients WHERE workspace=$1", address).Scan(&total, &verified); err != nil {
		return err
	}
	if verified {
		return &Error{409, "This address is already verified."}
	}
	if err := q.emailLimit("verify", now, time.Hour, 10); err != nil {
		return err
	}
	hash := fmt.Sprintf("inbox:%x", sha256.Sum256([]byte(address)))
	if err := q.emailLimit(hash+":minute", now, time.Minute, 1); err != nil {
		return err
	}
	if err := q.emailLimit(hash+":hour", now, time.Hour, 3); err != nil {
		return err
	}
	var id string
	candidate := uuid()
	err = q.row(`INSERT INTO overline.email_recipients AS r(workspace,id,email,created) VALUES($1,$2,$3,$4)
 ON CONFLICT(workspace,email) DO UPDATE SET token_hash=NULL,expires=NULL WHERE NOT r.verified RETURNING id`, candidate, address, now).Scan(&id)
	if err != nil {
		return err
	}
	if total >= 10 && id == candidate {
		return &Error{409, "This workspace has reached 10 recipients."}
	}
	if err = q.exec("UPDATE overline.email_outbox SET state='cancelled',lease=NULL,lease_until=NULL,detail='Superseded' WHERE workspace=$1 AND recipient=$2 AND event='verify' AND state='queued'", id); err != nil {
		return err
	}
	return q.exec("INSERT INTO overline.email_outbox(workspace,id,recipient,event,due,created) VALUES($1,$2,$3,'verify',$4,$4)", uuid(), id, now)
}

func parseEmailSettings(raw any, source string) (emaildelivery.Settings, error) {
	obj, _ := raw.(object)
	v := input{values: obj}
	s := emaildelivery.Settings{
		Offline: v.boolean("offline", nil), CPU: v.integer("cpu", nil, 0, 100), Memory: v.integer("memory", nil, 0, 100), Disk: v.integer("disk", nil, 0, 100),
		Checks: v.boolean("checks", nil), Containers: v.boolean("containers", nil), Recovery: v.boolean("recovery", nil),
		Sustain: v.integer("sustain", nil, 0, 60), Cooldown: v.integer("cooldown", nil, 0, 1440),
	}
	if v.err != nil {
		return s, v.err
	}
	if len(obj) != 9 {
		return s, bad("Check the alert settings.")
	}
	if source == "monitors" && (s.Offline || s.Checks || s.Containers || s.CPU+s.Memory+s.Disk+s.Sustain != 0) {
		return s, bad("Choose server conditions only for server alerts.")
	}
	if source == "servers" && !s.Offline && !s.Checks && !s.Containers && s.CPU+s.Memory+s.Disk == 0 {
		return s, bad("Choose at least one server condition.")
	}
	return s, nil
}

func (q *request) addEmailRule(now int64) error {
	name, problem := Text(q.values["name"], "Rule name", 80, false)
	if problem != nil {
		return problem
	}
	source := q.choice("source", q.values["source"], "servers", "monitors")
	target, ok := q.values["targetId"].(string)
	recipients, _ := q.values["recipientIds"].([]any)
	if q.err != nil || !ok || len(q.values) != 5 || len(recipients) < 1 || len(recipients) > 10 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return bad("Choose an alert source and verified recipients.")
	}
	settings, err := parseEmailSettings(q.values["settings"], source)
	if err != nil {
		return err
	}
	var count int
	if err = q.row("SELECT count(*) FROM overline.email_rules WHERE workspace=$1").Scan(&count); err != nil {
		return err
	}
	if count >= 20 {
		return &Error{409, "This workspace has reached 20 email rules."}
	}
	var server, monitor any
	if target != "" {
		if !linkID.MatchString(target) {
			return bad("Choose a valid target.")
		}
		table := "servers"
		if source == "servers" {
			server = target
		} else {
			monitor = target
			table = "monitors"
		}
		var selected string
		if err = q.row("SELECT id FROM overline."+table+" WHERE workspace=$1 AND id=$2 FOR KEY SHARE", target).Scan(&selected); err != nil {
			return err
		}
	}
	id := uuid()
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err = q.exec("INSERT INTO overline.email_rules(workspace,id,name,source,server,monitor,settings,created) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", id, name, source, server, monitor, string(encoded), now); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, item := range recipients {
		dst, _ := item.(string)
		if !linkID.MatchString(dst) || seen[dst] {
			return bad("Choose distinct recipients.")
		}
		seen[dst] = true
		// The workspace lock makes repeated clicks and concurrent saves atomic.
		var duplicate bool
		if err = q.row(`SELECT EXISTS(SELECT FROM overline.email_rules r JOIN overline.email_targets t
		ON t.workspace=r.workspace AND t.rule=r.id
		WHERE r.workspace=$1 AND t.recipient=$2 AND r.source=$3 AND r.settings=$4::jsonb
		AND ($5::text='' OR coalesce(r.server,r.monitor,'') IN ('',$5)))`,
			dst, source, string(encoded), target).Scan(&duplicate); err != nil {
			return err
		}
		if duplicate {
			return &Error{409, "This recipient already has a matching rule for this source. Review existing rules."}
		}
		if err = q.changed(`INSERT INTO overline.email_targets(workspace,rule,recipient)
  SELECT workspace,$2,id FROM overline.email_recipients WHERE workspace=$1 AND id=$3 AND verified`, id, dst); err != nil {
			return err
		}
	}
	return nil
}

func (q *request) testEmailRule(id string, now int64) error {
	var enabled bool
	if err := q.row("SELECT enabled FROM overline.email_rules WHERE workspace=$1 AND id=$2 FOR UPDATE", id).Scan(&enabled); err != nil {
		return err
	}
	if !enabled {
		return &Error{409, "Enable this rule before testing it."}
	}
	if err := q.emailLimit("test", now, time.Minute, 1); err != nil {
		return err
	}
	return q.changed(`INSERT INTO overline.email_outbox(workspace,id,recipient,rule,event,due,created)
 SELECT workspace,gen_random_uuid()::text,recipient,rule,'test',$3,$3 FROM overline.email_targets WHERE workspace=$1 AND rule=$2`, id, now)
}
