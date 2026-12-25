package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/apihttp"
	"github.com/shady-labs/cockblock-api/internal/postgres"
)

type keyRequest struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	Days   int      `json:"expiresInDays"`
}

func parseKey(data []byte) (keyRequest, error) {
	var input keyRequest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, fail(400, "Enter a key name, scopes and expiration.")
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 64 || strings.IndexFunc(input.Name, unicode.IsControl) != -1 {
		return input, fail(400, "Name the key using 1–64 characters.")
	}
	if input.Days < 1 || input.Days > 365 {
		return input, fail(400, "Choose an expiration from 1 to 365 days.")
	}
	if len(input.Scopes) == 0 {
		return input, fail(400, "Choose at least one scope.")
	}
	for i, scope := range input.Scopes {
		if slices.Contains(input.Scopes[:i], scope) {
			return input, fail(400, "Choose each scope once.")
		}
		switch scope {
		case "monitors:read", "monitors:write", "incidents:read", "incidents:write", "servers:read",
			"status:read", "status:write", "alerts:read", "alerts:write", "deployments:read", "deployments:write":
		default:
			return input, fail(400, "Choose a supported scope.")
		}
	}
	return input, nil
}

const developerPath = "/app/api/developers"
const keyFields = `id,name,client,scopes,created,expires,last_used AS "lastUsed",revoked`

func collect(ctx context.Context, tx pgx.Tx, query string, slug string) ([]object, error) {
	rows, err := tx.Query(ctx, query, slug)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToMap)
}

func developerOverview(ctx context.Context, tx pgx.Tx, slug string) (object, error) {
	keys, err := collect(ctx, tx, `SELECT `+keyFields+` FROM overline.developer_keys WHERE workspace=$1
  ORDER BY (revoked IS NULL AND expires > (extract(epoch from now())*1000)::bigint) DESC,created DESC,id LIMIT 100`, slug)
	if err != nil {
		return nil, err
	}
	audit, err := collect(ctx, tx, `SELECT a.key_id AS "keyId",k.name,a.action,a.created FROM overline.developer_audit a
  JOIN overline.developer_keys k ON k.workspace=a.workspace AND k.id=a.key_id
  WHERE a.workspace=$1 ORDER BY a.created DESC,a.id LIMIT 100`, slug)
	if err != nil {
		return nil, err
	}
	events, err := collect(ctx, tx, postgres.DeploymentHistory, slug)
	return object{"keys": keys, "audit": audit, "deployments": events}, err
}

// Session-only route. Admin visits and bearer keys must never mint credentials.
func (h *handler) developers(w http.ResponseWriter, r *http.Request, path, slug, user string) error {
	if len(r.Header.Values("Authorization")) > 0 {
		return signedOut
	}
	if strings.HasPrefix(path, developerPath+"/requests/") {
		return h.consent(w, r, strings.TrimPrefix(path, developerPath+"/requests/"), slug, user)
	}
	if path == developerPath+"/activity" && r.Method == "GET" {
		return h.activity(w, r, slug, user)
	}
	if strings.HasPrefix(path, developerPath+"/plans/") {
		return h.review(w, r, strings.TrimPrefix(path, developerPath+"/plans/"), slug, user)
	}
	var input keyRequest
	var id string
	switch {
	case path == developerPath && r.Method == "POST":
		data, err := requestBody(r, 4096)
		if err != nil {
			return err
		}
		input, err = parseKey(data)
		if err != nil {
			return err
		}
	case path == developerPath && r.Method == "GET":
	case r.Method == "DELETE":
		id = strings.TrimPrefix(path, developerPath+"/")
		if uuid.Validate(id) != nil {
			return missing
		}
	default:
		return missing
	}
	ctx := r.Context()
	status := 200
	var body object
	opts := pgx.TxOptions{}
	if r.Method == "GET" {
		opts = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}
	err := pgx.BeginTxFunc(ctx, h.pool, opts, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		if r.Method == "GET" {
			var err error
			body, err = developerOverview(ctx, tx, slug)
			return err
		}
		if r.Method == "DELETE" {
			tag, err := tx.Exec(ctx, "UPDATE overline.developer_keys SET revoked=$3 WHERE workspace=$1 AND id=$2 AND revoked IS NULL", slug, id, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return missing
			}
			status = 204
			return postgres.AuditDeveloper(ctx, tx, slug, id, "Key revoked", now)
		}
		if err := checkIssuance(ctx, tx, slug, user, now); err != nil {
			return err
		}
		token := "dbk_" + opaque()
		id = uuid.NewString()
		expires := now + int64(input.Days)*86400000
		rows, err := tx.Query(ctx, `INSERT INTO overline.developer_keys (workspace,issuer,id,name,token_hash,scopes,created,expires)
   VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+keyFields, slug, user, id, input.Name, digest(token), input.Scopes, now, expires)
		if err != nil {
			return err
		}
		key, err := pgx.CollectOneRow(rows, pgx.RowToMap)
		if err != nil {
			return err
		}
		status = 201
		body = object{"key": key, "token": token}
		return postgres.AuditDeveloper(ctx, tx, slug, id, "Key issued", now)
	})
	if err != nil {
		return err
	}
	apihttp.DashboardJSON(w, status, body)
	return nil
}

func checkIssuance(ctx context.Context, tx pgx.Tx, slug, user string, now int64) error {
	// Serialize issuance for this workspace before counting the daily and active limits.
	var owner string
	err := tx.QueryRow(ctx, "SELECT m.user_id FROM overline.workspaces w JOIN overline.app_members m ON m.workspace=w.slug JOIN overline.app_users u ON u.id=m.user_id WHERE w.slug=$1 AND m.user_id=$2 AND NOT u.suspended FOR UPDATE OF w,m", slug, user).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return signedOut
	}
	if err != nil {
		return err
	}
	var active, recent int
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE revoked IS NULL AND expires>$2),
   count(*) FILTER (WHERE created>$3) FROM overline.developer_keys WHERE workspace=$1`, slug, now, now-86400000).Scan(&active, &recent)
	if err != nil {
		return err
	}
	if active >= 25 {
		return fail(409, "Revoke a key before creating more than 25 active keys.")
	}
	if recent >= 50 {
		return fail(429, "A workspace may issue 50 keys per day.")
	}
	return nil
}
