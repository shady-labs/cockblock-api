package features

import (
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
)

var linkID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// ServeDashboardLinks accepts only a workspace resolved by the browser router.
// Do not expose this topology through legacy keys or either scoped inventory read.
func ServeDashboardLinks(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, workspace string) {
	serveResource(w, r, pool, workspace, "links")
}

func (q *request) links() (result, error) {
	if q.path != "/app/api/links" || q.slug == "" {
		return result{}, missing
	}
	if q.method == http.MethodGet {
		return q.list(`SELECT monitor AS "monitorId",server AS "serverId"
 FROM overline.monitor_servers WHERE workspace=$1 ORDER BY monitor,server`)
	}
	if q.method != http.MethodPost {
		return result{}, missing
	}
	if q.err != nil {
		return result{}, q.err
	}
	monitor, _ := q.values["monitorId"].(string)
	server, _ := q.values["serverId"].(string)
	linked, ok := q.values["linked"].(bool)
	if len(q.values) != 3 || !ok || !linkID.MatchString(monitor) || !linkID.MatchString(server) {
		return result{}, bad("Choose a monitor, a server and whether to link them.")
	}

	// Lock both identities in a fixed order until commit. A foreign or deleted
	// reference is indistinguishable from a missing one, including on unlink.
	var id string
	if err := q.row("SELECT id FROM overline.monitors WHERE workspace=$1 AND id=$2 FOR SHARE", monitor).Scan(&id); err != nil {
		return result{}, err
	}
	if err := q.row("SELECT id FROM overline.servers WHERE workspace=$1 AND id=$2 FOR KEY SHARE", server).Scan(&id); err != nil {
		return result{}, err
	}
	stmt := "DELETE FROM overline.monitor_servers WHERE workspace=$1 AND monitor=$2 AND server=$3"
	if linked {
		stmt = "INSERT INTO overline.monitor_servers (workspace,monitor,server) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING"
	}
	return result{http.StatusNoContent, nil}, q.exec(stmt, monitor, server)
}
