package service

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

// Radar has its own explicit publication list, independent of status-page
// membership. Edits to the name or destination stop sharing the monitor.
var catalog = []struct{ slug, label, url, id string }{
	{"down-bad", "down bad gateway", "https://overline-pilot.vercel.app/", "b45b2937-b6df-40b1-bbb0-cf9bd0bd71df"},
	{"github", "GitHub Homepage", "https://github.com/", "f5b4e195-f486-4d72-9d27-ffd024d83a89"},
	{"cloudflare", "Cloudflare", "https://www.cloudflare.com/", "2455e219-7a84-495c-9de0-9968bb96392f"},
	{"npm", "npm Registry", "https://registry.npmjs.org/", "84f9aaf5-112b-48f4-951b-2a97e116f575"},
	{"api", "down bad API", "https://overline-pilot.vercel.app/health", "58f6cecf-d2ac-4b04-9d24-1164c565fd47"},
	{"status", "down bad status", "https://overline-pilot.vercel.app/status/pilot", "8768465d-6e42-411c-92c9-798c789300a3"},
	{"github-status", "GitHub Status API", "https://www.githubstatus.com/api/v2/status.json", "c65f0e48-d39b-4b79-8afa-410fc20fb4be"},
	{"supabase", "Supabase", "https://supabase.com/", "13b31adf-5d36-4704-8cb8-5be2b93b1747"},
	{"vercel", "Vercel", "https://vercel.com/", "9f59d319-8a3a-4eb1-8d44-f335f0c33ba3"},
	{"docker", "Docker Hub", "https://hub.docker.com/", "9c81f8a0-6a0a-4d7d-a8c0-a655504f7267"},
}

type radarItem struct {
	Slug      string          `json:"slug"`
	Name      string          `json:"name"`
	State     string          `json:"state"`
	Period    int             `json:"period"`
	Checked   *int64          `json:"checked"`
	Samples   json.RawMessage `json:"samples"`
	Incidents json.RawMessage `json:"incidents"`
	Windows   json.RawMessage `json:"windows"`
}

const radarSQL = `WITH catalog AS (
 SELECT * FROM unnest($1::text[], $2::text[], $3::text[], $4::text[])
 WITH ORDINALITY AS c(slug,id,label,url,position)
)
SELECT c.slug,c.label,m.state,m.period,m.checked,
 (SELECT json_agg(s ORDER BY s.time) FROM (
   SELECT time,state,latency FROM overline.checks WHERE workspace=m.workspace AND monitor=m.id
   ORDER BY time DESC LIMIT 24
 ) s),
 (SELECT json_agg(i ORDER BY i.opened DESC) FROM (
   SELECT opened,resolved FROM overline.incidents WHERE workspace=m.workspace AND monitor=m.id
   AND automatic AND opened >= $5::bigint-7776000000 ORDER BY opened DESC LIMIT 12
 ) i),
 (SELECT json_agg(h ORDER BY h.days) FROM (
   SELECT days,count(*) AS total,count(*) FILTER (WHERE x.state!='down') AS passing,min(x.time) AS since
   FROM overline.checks x JOIN (VALUES(1),(7),(30),(90)) d(days) ON x.time >= $5::bigint-days::bigint*86400000
   WHERE x.workspace=m.workspace AND x.monitor=m.id AND x.time BETWEEN $5::bigint-7776000000 AND $5
    AND x.state!='pending' GROUP BY days
 ) h)
FROM catalog c JOIN overline.monitors m ON m.workspace='pilot' AND m.id=c.id
AND m.target=c.url AND m.name=c.label AND m.kind='http' AND NOT m.paused
JOIN overline.workspaces w ON w.slug=m.workspace AND w.page_enabled
ORDER BY c.position`

func readRadar(ctx context.Context, db *postgres.Store) ([]radarItem, error) {
	var slugs, ids, labels, urls []string
	for _, c := range catalog {
		slugs = append(slugs, c.slug)
		ids = append(ids, c.id)
		labels = append(labels, c.label)
		urls = append(urls, c.url)
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	rows, err := db.Pool().Query(ctx, radarSQL, slugs, ids, labels, urls, time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]radarItem, 0, len(catalog))
	for rows.Next() {
		var item radarItem
		if err := rows.Scan(&item.Slug, &item.Name, &item.State, &item.Period, &item.Checked, &item.Samples, &item.Incidents, &item.Windows); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// One bounded query per warm instance per refresh period, including failures.
func radarHandler(read func(context.Context) ([]radarItem, error)) http.HandlerFunc {
	var mu sync.Mutex
	var next time.Time
	var items []radarItem
	var err error
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if time.Now().After(next) {
			items, err = read(r.Context())
			next = time.Now().Add(25 * time.Second)
			if err != nil {
				next = time.Now().Add(3 * time.Second)
			}
		}
		data, failed := items, err != nil
		mu.Unlock()
		if failed {
			failure(w, 503, "Radar is temporarily unavailable.")
			return
		}
		apihttp.JSON(w, 200, map[string]any{"items": data})
	}
}
