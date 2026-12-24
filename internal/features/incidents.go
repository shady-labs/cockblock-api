package features

import (
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

var incidentPath = regexp.MustCompile(`^/v1/incidents/([a-f0-9-]+)/updates$`)

// Only expose the three public update fields. The ordinal is a stable tie
// breaker for entries inserted within the same millisecond.
const incidentsSQL = `SELECT i.id,i.monitor,i.title,i.impact,i.state,i.published,i.automatic,
 i.opened,i.resolved,ic.component,COALESCE(u.updates,'[]'::json) AS updates
 FROM overline.incidents i
 LEFT JOIN overline.monitors m ON m.workspace=i.workspace AND m.id=i.monitor
 LEFT JOIN overline.incident_components ic ON ic.workspace=i.workspace AND ic.incident=i.id
 LEFT JOIN LATERAL (
  SELECT json_agg(json_build_object('time',r.time,'state',r.state,'message',r.message)
    ORDER BY r.time DESC,r.ordinal DESC) AS updates FROM (
    SELECT time,state,message,ordinal FROM overline.incident_updates
     WHERE workspace=i.workspace AND incident=i.id ORDER BY time DESC,ordinal DESC LIMIT 30
  ) r
 ) u ON true
 WHERE i.workspace=$1 AND (NOT $2::boolean OR (i.published AND (NOT i.automatic OR m.published)))
 ORDER BY i.resolved IS NOT NULL,i.opened DESC LIMIT 100`

func (q *request) incidents() (result, error) {
	if q.path == "/v1/incidents" && q.method == "GET" {
		items, err := q.all(incidentsSQL, q.r.URL.Query().Get("published") == "true")
		for _, item := range items {
			if item["component"] == nil {
				delete(item, "component")
			}
		}
		return ok(object{"items": items}), err
	}
	m := incidentPath.FindStringSubmatch(q.path)
	if q.method != "POST" || m == nil && q.path != "/v1/incidents" {
		return result{}, missing
	}
	var component string
	if m == nil && q.values["componentId"] != nil {
		component = q.text("componentId", 36, nil)
		if q.values["monitorId"] != nil {
			q.check(bad("Choose one affected component."))
		}
	}
	state := q.choice("state", q.values["state"], "investigating", "identified", "monitoring", "resolved")
	message := q.text("message", 1500, nil)
	if q.err != nil {
		return result{}, q.err
	}
	if m != nil {
		return result{204, nil}, q.appendUpdate(m[1], state, message, time.Now().UnixMilli())
	}
	monitor := q.monitorReference()
	title := q.text("title", 100, nil)
	impact := q.choice("impact", q.values["impact"], "minor", "major", "maintenance")
	published := q.boolean("published", false)
	if q.err != nil {
		return result{}, q.err
	}
	if component != "" {
		err := q.row("SELECT id FROM overline.status_components WHERE workspace=$1 AND id=$2 FOR KEY SHARE", component).Scan(&component)
		if errors.Is(err, pgx.ErrNoRows) {
			return result{}, bad("Choose a component in this workspace.")
		}
		if err != nil {
			return result{}, err
		}
	}
	id, now := uuid(), time.Now().UnixMilli()
	err := q.exec(`INSERT INTO overline.incidents (workspace,id,monitor,title,impact,state,published,automatic,opened,resolved)
  VALUES ($1,$2,$3,$4,$5,$6,$7,false,$8,$9)`, id, monitor, title, impact, state, published, now, resolution(state, now))
	if err != nil {
		return result{}, err
	}
	if err = q.insertUpdate(id, state, message, now); err != nil {
		return result{}, err
	}
	if component != "" {
		err = q.exec("INSERT INTO overline.incident_components (workspace,incident,component) VALUES ($1,$2,$3)", id, component)
	}
	return result{201, object{"id": id}}, err
}

func resolution(state string, now int64) any {
	if state == "resolved" {
		return now
	}
	return nil
}

func (q *request) insertUpdate(id, state, message string, now int64) error {
	return q.exec(`INSERT INTO overline.incident_updates (workspace,incident,time,state,message)
  VALUES ($1,$2,$3,$4,$5)`, id, now, state, message)
}

func (q *request) appendUpdate(id, state, message string, now int64) error {
	err := q.changed("UPDATE overline.incidents SET state=$3,resolved=$4 WHERE workspace=$1 AND id=$2", id, state, resolution(state, now))
	if err != nil {
		return err
	}
	return q.insertUpdate(id, state, message, now)
}

func (q *request) resolveAutomatic(monitor, message string, now int64) error {
	var id string
	err := q.row(`SELECT id FROM overline.incidents
 WHERE workspace=$1 AND monitor=$2 AND automatic AND resolved IS NULL FOR UPDATE`, monitor).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.appendUpdate(id, "resolved", message, now)
}
