package agents

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/features"
)

var (
	stableVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
	utcWindow     = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]-([01][0-9]|2[0-3]):[0-5][0-9]$`)
	badUpdate     = &features.Error{Status: 400, Message: "Invalid agent update data."}
)

func validInstall(kind any) bool {
	switch kind {
	case "windows", "macos", "linux", "docker":
		return true
	}
	return false
}

// An older reporter has no version header. Never attribute its new sample to
// the previous binary, even after an automatic rollback.
func agentBuild(values []string) (object, error) {
	if len(values) == 0 {
		return object{}, nil
	}
	var build object
	if len(values) != 1 || len(values[0]) > 256 || json.Unmarshal([]byte(values[0]), &build) != nil || len(build) != 2 {
		return nil, badUpdate
	}
	version, _ := build["version"].(string)
	if !stableVersion.MatchString(version) || !validInstall(build["kind"]) {
		return nil, badUpdate
	}
	return build, nil
}

func validateStatus(status object) error {
	v := validator{}
	v.fields(status, "managed", "kind", "state", "latest", "checkedAt", "updatedAt", "checkId")
	v.choice(status["state"], "state", "idle", "checking", "current", "available", "scheduled", "updating", "failed", "rolled_back")
	if _, ok := status["managed"].(bool); !ok || !validInstall(status["kind"]) {
		return badUpdate
	}
	if val, ok := status["latest"]; ok {
		if version, ok := val.(string); !ok || version != "" && !stableVersion.MatchString(version) {
			return badUpdate
		}
	}
	for _, key := range []string{"checkedAt", "updatedAt", "checkId"} {
		if val, ok := status[key]; ok {
			v.integer(val, key, 0, 253402300799999) // UTC milliseconds through year 9999.
		}
	}
	if v.err != nil {
		return badUpdate
	}
	return nil
}

type updatePolicy struct {
	Automatic bool   `json:"automatic"`
	Pin       string `json:"pin"`
	WindowUTC string `json:"windowUTC"`
	CheckID   int64  `json:"checkId"`
}

type hostPolicy struct {
	updatePolicy
	Version    string `json:"version"`
	ReportedAt int64  `json:"reportedAt"`
}

// The host helper can read only its own policy and replace its own status.
// The newest report, never the helper, supplies the running version and time.
func (s Server) hostUpdates(w http.ResponseWriter, r *http.Request) error {
	key := reportKey.FindStringSubmatch(r.Header.Get("Authorization"))
	if key == nil || len(r.Header.Values("Authorization")) != 1 {
		return invalidToken
	}
	ctx := r.Context()
	switch r.Method {
	case "GET":
		var policy hostPolicy
		err := s.Pool.QueryRow(ctx, `SELECT update_policy, COALESCE(agent_build->>'version',''),
 COALESCE((history->-1->>'time')::bigint,0)
 FROM overline.servers WHERE token_hash=$1`, hash(key[1])).Scan(&policy.updatePolicy, &policy.Version, &policy.ReportedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalidToken
		}
		if err != nil {
			return err
		}
		apihttp.JSON(w, 200, policy)
	case "POST":
		status, e := features.Body(r)
		if e != nil {
			return e
		}
		if err := validateStatus(status); err != nil {
			return err
		}
		raw, err := json.Marshal(status)
		if err != nil {
			return err
		}
		tag, err := s.Pool.Exec(ctx, `UPDATE overline.servers SET updater_status=$2::jsonb WHERE token_hash=$1`, hash(key[1]), string(raw))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return invalidToken
		}
		apihttp.JSON(w, 204, nil)
	default:
		return missing
	}
	return nil
}

// Both inputs are canonical stable tags. Compare components numerically.
func olderVersion(candidate, current string) bool {
	installed := strings.Split(current[1:], ".")
	for i, part := range strings.Split(candidate[1:], ".") {
		a, _ := strconv.Atoi(part)
		b, _ := strconv.Atoi(installed[i])
		if a != b {
			return a < b
		}
	}
	return false
}

func validWindow(window string) bool {
	if window == "" {
		return true
	}
	if !utcWindow.MatchString(window) {
		return false
	}
	start, _ := time.Parse("15:04", window[:5])
	end, _ := time.Parse("15:04", window[6:])
	span := end.Sub(start)
	if span < 0 {
		span += 24 * time.Hour
	}
	return span >= 5*time.Minute
}

func (p *updatePolicy) apply(body object, version string, now int64) error {
	if len(body) == 1 && body["check"] == true {
		if p.CheckID != 0 && now-p.CheckID < time.Minute.Milliseconds() {
			return &features.Error{Status: 429, Message: "Wait a minute before requesting another check."}
		}
		p.CheckID = now
		return nil
	}
	auto, a := body["automatic"].(bool)
	pin, b := body["pin"].(string)
	window, c := body["windowUTC"].(string)
	if len(body) != 3 || !a || !b || !c || pin != "" && !stableVersion.MatchString(pin) || !validWindow(window) {
		return &features.Error{Status: 400, Message: "Provide automatic, a stable vX.Y.Z pin or blank, and a UTC HH:MM-HH:MM window of at least 5 minutes or blank."}
	}
	if pin != "" && (!stableVersion.MatchString(version) || olderVersion(pin, version)) {
		return &features.Error{Status: 409, Message: "Wait for a versioned report or choose the installed version or newer."}
	}
	p.Automatic, p.Pin, p.WindowUTC = auto, pin, window
	return nil
}

func (s Server) savePolicy(w http.ResponseWriter, r *http.Request, workspace, id string) error {
	body, e := features.Body(r)
	if e != nil {
		return e
	}
	ctx := r.Context()
	var policy updatePolicy
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var version string
		var managed bool
		err := tx.QueryRow(ctx, `SELECT update_policy, COALESCE(agent_build->>'version',''),
 COALESCE(updater_status->'managed'='true'::jsonb,false)
 FROM overline.servers WHERE workspace=$1 AND id=$2 FOR UPDATE`, workspace, id).Scan(&policy, &version, &managed)
		if errors.Is(err, pgx.ErrNoRows) {
			return missing
		}
		if err != nil {
			return err
		}
		if !managed {
			return &features.Error{Status: 409, Message: "Enable the updater on this machine first."}
		}
		if err := policy.apply(body, version, time.Now().UnixMilli()); err != nil {
			return err
		}
		raw, err := json.Marshal(policy)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE overline.servers SET update_policy=$3::jsonb WHERE workspace=$1 AND id=$2`, workspace, id, string(raw))
		return err
	})
	if err != nil {
		return err
	}
	apihttp.DashboardJSON(w, 200, policy)
	return nil
}
