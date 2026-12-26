package agents

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/features"
	"github.com/shady-labs/cockblock-api/internal/postgres"
	"github.com/shady-labs/cockblock-api/internal/worker"
)

var (
	claimKey     = regexp.MustCompile("^Bearer (ovi_[A-Za-z0-9_-]{43})$")
	reportKey    = regexp.MustCompile("^Bearer (ova_[A-Za-z0-9_-]{43})$")
	serverID     = regexp.MustCompile("^/v1/servers/([a-f0-9-]+)$")
	invalidToken = &features.Error{Status: 401, Message: "Invalid agent token."}
	missing      = &features.Error{Status: 404, Message: "Resource not found."}
)

func newKey(prefix string) string {
	var b [32]byte
	rand.Read(b[:])
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}
func hash(key string) string { sum := sha256.Sum256([]byte(key)); return hex.EncodeToString(sum[:]) }

type Server struct{ Pool *pgxpool.Pool }

func (s Server) Serve(w http.ResponseWriter, r *http.Request, slug string) {
	respond(w, s.route(w, r, slug, false))
}

// Dashboard is called only after the origin, session and workspace checks.
func (s Server) Dashboard(w http.ResponseWriter, r *http.Request, slug string) {
	respond(w, s.route(w, r, slug, true))
}

func respond(w http.ResponseWriter, err error) {
	if err != nil {
		var problem *features.Error
		if !errors.As(err, &problem) {
			problem = &features.Error{Status: 500, Message: "Unexpected service error."}
		}
		if problem.Status == 401 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="overline"`)
		}
		apihttp.JSON(w, problem.Status, object{"error": problem.Message})
	}
}
func (s Server) route(w http.ResponseWriter, r *http.Request, slug string, dashboard bool) error {
	ctx := r.Context()
	path := r.URL.EscapedPath()
	if slug == "" {
		if path == "/v1/agent/updates" {
			return s.hostUpdates(w, r)
		}
		if r.Method != "POST" {
			return missing
		}
		switch path {
		case "/v1/agent/claim":
			code := claimKey.FindStringSubmatch(r.Header.Get("Authorization"))
			denied := &features.Error{Status: 401, Message: "Invalid, expired or already used install code."}
			if code == nil {
				return denied
			}
			token := newKey("ova_")
			tag, err := s.Pool.Exec(ctx, "UPDATE overline.servers SET token_hash=$1,enrollment_digest=NULL WHERE token_hash=$2 AND created>=$3", hash(token), hash(code[1]), time.Now().Add(-15*time.Minute).UnixMilli())
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return denied
			}
			apihttp.Text(w, 200, token)
			return nil
		case "/v1/agent/report":
			key := reportKey.FindStringSubmatch(r.Header.Get("Authorization"))
			if key == nil || len(r.Header.Values("Authorization")) != 1 {
				return invalidToken
			}
			body, e := features.Body(r)
			if e != nil {
				return e
			}
			build, err := agentBuild(r.Header.Values("Downbad-Agent"))
			if err != nil {
				return err
			}
			data, err := sample(body)
			if err != nil {
				return err
			}
			err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
				var history []object
				var workspace, server string
				err := tx.QueryRow(ctx, "SELECT workspace,id,history FROM overline.servers WHERE token_hash=$1 FOR UPDATE", hash(key[1])).Scan(&workspace, &server, &history)
				if errors.Is(err, pgx.ErrNoRows) {
					return invalidToken
				}
				if err != nil {
					return err
				}
				now := time.Now().UnixMilli()
				if n := len(history); n > 0 {
					prev := history[n-1]
					stamp, _ := prev["time"].(float64)
					if now-int64(stamp) < 15000 {
						return &features.Error{Status: 429, Message: "Report too frequent."}
					}
					if services, ok := prev["services"].(object); ok {
						delete(services, "containers")
					}
					history = history[max(0, n-59):]
				}
				if err := postgres.RecordMetrics(ctx, tx, workspace, server, now, data); err != nil {
					return err
				}
				data["time"] = now
				if svc, ok := data["services"].(object); ok {
					if age, ok := svc["dockerAgeSeconds"].(int64); ok {
						svc["dockerObservedAt"] = now - age*1000
					}
					if svc["checksComplete"] == true {
						svc["checksObservedAt"] = now
					}
				}
				raw, err := json.Marshal(append(history, data))
				if err != nil {
					return err
				}
				buildJSON, err := json.Marshal(build)
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "UPDATE overline.servers SET history=$2::jsonb, agent_build=$3::jsonb WHERE token_hash=$1", hash(key[1]), string(raw), string(buildJSON))
				if err == nil && len(history) == 0 {
					return features.CompleteCoverage(ctx, tx, workspace, server)
				}
				return err
			})
			if err != nil {
				return err
			}
			apihttp.JSON(w, 204, nil)
			return nil
		}
		return missing
	}
	if dashboard && r.Method == "POST" && strings.HasSuffix(path, "/updates") {
		match := serverID.FindStringSubmatch(strings.TrimSuffix(path, "/updates"))
		if match == nil {
			return missing
		}
		return s.savePolicy(w, r, slug, match[1])
	}
	if r.Method == "GET" && strings.HasSuffix(path, "/history") {
		match := serverID.FindStringSubmatch(strings.TrimSuffix(path, "/history"))
		if match == nil {
			return missing
		}
		result, err := postgres.ServerHistory(ctx, s.Pool, slug, match[1], r.URL.Query().Get("range"))
		if errors.Is(err, pgx.ErrNoRows) {
			return missing
		}
		if err != nil {
			return err
		}
		apihttp.JSON(w, 200, result)
		return nil
	}
	if strings.HasSuffix(path, "/recover") && r.Method == "POST" {
		match := serverID.FindStringSubmatch(strings.TrimSuffix(path, "/recover"))
		if match == nil {
			return missing
		}
		body, e := features.Body(r)
		if e != nil {
			return e
		}
		name, e := features.Text(body["expectedName"], "name", 64, false)
		if e != nil {
			return e
		}
		tag, err := s.Pool.Exec(ctx, `DELETE FROM overline.servers WHERE workspace=$1 AND id=$2 AND name=$3 AND enrollment_digest=token_hash
AND created<$4 AND jsonb_array_length(history)=0`, slug, match[1], name, time.Now().Add(-15*time.Minute).UnixMilli())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return &features.Error{Status: 409, Message: "Only an expired unclaimed install can be cleared. Refresh Infrastructure."}
		}
		apihttp.JSON(w, 204, nil)
		return nil
	}
	if path == "/v1/servers" && r.Method == "GET" {
		rows, err := s.Pool.Query(ctx, `SELECT id,name,history,created,
 CASE WHEN $3 THEN coalesce(updater_status,'{}'::jsonb) || coalesce(agent_build,'{}'::jsonb) END,
 CASE WHEN $3 THEN update_policy END,CASE
 WHEN jsonb_array_length(history)>0 THEN 'active'
 WHEN enrollment_digest=token_hash AND created<$2 THEN 'expired'
 WHEN EXISTS(SELECT FROM overline.device_requests d WHERE d.workspace=s.workspace AND d.server_id=s.id AND d.machine_progress='failed') THEN 'failed'
 WHEN enrollment_digest=token_hash THEN 'unclaimed'
 ELSE 'claimed' END FROM overline.servers s WHERE workspace=$1 ORDER BY created,id`, slug, time.Now().Add(-15*time.Minute).UnixMilli(), dashboard)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (object, error) {
			var id, name, enrollment string
			var created int64
			var history []json.RawMessage
			var agent, policy object
			if err := row.Scan(&id, &name, &history, &created, &agent, &policy, &enrollment); err != nil {
				return nil, err
			}
			state, err := serverState(history, now)
			item := object{"id": id, "name": name, "history": history, "state": state, "enrollmentState": enrollment, "createdAt": created}
			if dashboard {
				item["updatePolicy"] = policy
				if len(agent) > 0 {
					item["agent"] = agent
				}
			}
			return item, err
		})
		if err != nil {
			return err
		}
		apihttp.JSON(w, 200, object{"items": items})
		return nil
	}
	if path == "/v1/servers" && r.Method == "POST" {
		body, e := features.Body(r)
		if e != nil {
			return e
		}
		name, e := features.Text(body["name"], "name", 64, false)
		if e != nil {
			return e
		}
		var id string
		prefix, field := "ova_", "token"
		if body["install"] == true {
			prefix, field = "ovi_", "code"
		}
		key := newKey(prefix)
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			var err error
			id, err = Register(ctx, tx, slug, name, "", key)
			return err
		})
		if err != nil {
			return err
		}
		apihttp.JSON(w, 201, object{"id": id, "name": name, field: key})
		return nil
	}
	if m := serverID.FindStringSubmatch(path); m != nil && r.Method == "DELETE" {
		tag, err := s.Pool.Exec(ctx, "DELETE FROM overline.servers WHERE workspace=$1 AND id=$2", slug, m[1])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return missing
		}
		apihttp.JSON(w, 204, nil)
		return nil
	}
	return missing
}
func serverState(history []json.RawMessage, now int64) (string, error) {
	if len(history) == 0 {
		return "pending", nil
	}
	last := history[len(history)-1]
	var m struct {
		Time                                    int64
		CPU, Memory, MemoryUsed, Disk, DiskUsed float64
	}
	if err := json.Unmarshal(last, &m); err != nil {
		return "", err
	}
	if now-m.Time > 90000 {
		return "offline", nil
	}
	if m.CPU >= 90 || m.MemoryUsed/m.Memory >= .9 || m.DiskUsed/m.Disk >= .9 {
		return "warning", nil
	}
	issues, err := worker.Issues(last)
	if err != nil {
		return "", err
	}
	if len(issues) > 0 {
		return "attention", nil
	}
	return "online", nil
}
