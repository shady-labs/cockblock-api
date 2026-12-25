package features

import (
	"regexp"
	"time"
)

var componentPath = regexp.MustCompile(`^/v1/status-page/components/([a-f0-9-]+)$`)
var componentStates = []string{"operational", "degraded", "down", "maintenance"}

func (q *request) page() (result, error) {
	if q.path == "/v1/status-page" && (q.method == "GET" || q.method == "PATCH") {
		if q.err != nil {
			return result{}, q.err
		}
		sql := `SELECT COALESCE(page_title,name) AS title,page_description AS description,
   page_enabled AS enabled,page_theme AS theme FROM overline.workspaces WHERE slug=$1`
		if q.method == "PATCH" {
			sql += " FOR UPDATE"
		}
		page, err := q.one(sql)
		if err != nil {
			return result{}, err
		}
		page["path"] = "/status/" + q.slug
		if q.method == "GET" {
			return ok(page), nil
		}
		page["title"] = q.text("title", 80, page["title"])
		page["description"] = q.text("description", 240, page["description"])
		if theme, ok := q.values["theme"]; ok {
			page["theme"] = q.choice("theme", theme, "light", "graphite")
		}
		page["enabled"] = q.boolean("enabled", page["enabled"])
		if q.err != nil {
			return result{}, q.err
		}
		err = q.changed(`UPDATE overline.workspaces SET page_title=$2,page_description=$3,page_enabled=$4,page_theme=$5
    WHERE slug=$1`, page["title"], page["description"], page["enabled"], page["theme"])
		return ok(page), err
	}
	if q.path == "/v1/status-page/components" {
		switch q.method {
		case "GET":
			components, err := q.all("SELECT id,name,state,'manual' AS freshness FROM overline.status_components WHERE workspace=$1 ORDER BY created,id")
			if err != nil {
				return result{}, err
			}
			monitors, err := q.all(`SELECT id,name,CASE WHEN paused THEN 'paused' ELSE state END AS state,
 checked AS "checkedAt", period AS "intervalSeconds", CASE WHEN paused THEN 'paused' WHEN checked IS NULL THEN 'pending'
 WHEN checked + period::bigint*1000 + 90000 < $2 THEN 'stale' ELSE 'fresh' END AS freshness
 FROM overline.monitors WHERE workspace=$1 AND published ORDER BY created,id`, time.Now().UnixMilli())
			return ok(object{"items": components, "monitors": monitors}), err
		case "POST":
			name := q.text("name", 80, nil)
			state := q.choice("state", q.get("state", "operational"), componentStates...)
			if q.err != nil {
				return result{}, q.err
			}
			item, err := q.one(`INSERT INTO overline.status_components (workspace,id,name,state,created)
      VALUES ($1,$2,$3,$4,$5) RETURNING id,name,state`, uuid(), name, state, time.Now().UnixMilli())
			return result{201, item}, err
		}
	}
	m := componentPath.FindStringSubmatch(q.path)
	if m == nil {
		return result{}, missing
	}
	switch q.method {
	case "PATCH":
		var name, state any
		if _, ok := q.values["name"]; ok {
			name = q.text("name", 80, nil)
		}
		if value, ok := q.values["state"]; ok {
			state = q.choice("state", value, componentStates...)
		}
		if q.err != nil {
			return result{}, q.err
		}
		item, err := q.one(`UPDATE overline.status_components SET name=COALESCE($3,name),state=COALESCE($4,state)
   WHERE workspace=$1 AND id=$2 RETURNING id,name,state`, m[1], name, state)
		return ok(item), err
	case "DELETE":
		return result{204, nil}, q.changed("DELETE FROM overline.status_components WHERE workspace=$1 AND id=$2", m[1])
	}
	return result{}, missing
}
