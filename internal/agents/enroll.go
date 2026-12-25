package agents

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shady-labs/cockblock-api/internal/features"
)

// Register serializes both manual and browser-approved installs against the workspace quota.
func Register(ctx context.Context, tx pgx.Tx, slug, name, issuer, key string) (string, error) {
	var enabled bool
	var limit, count int
	if err := tx.QueryRow(ctx, "SELECT agent_signup,server_limit FROM overline.workspaces WHERE slug=$1 FOR UPDATE", slug).Scan(&enabled, &limit); err != nil {
		return "", err
	}
	if !enabled {
		return "", &features.Error{Status: 403, Message: "Agent enrollment is disabled."}
	}
	if issuer != "" {
		var user string
		err := tx.QueryRow(ctx, `SELECT m.user_id FROM overline.app_members m JOIN overline.app_users u ON u.id=m.user_id
   WHERE m.workspace=$1 AND m.user_id=$2 AND NOT u.suspended FOR SHARE OF m,u`, slug, issuer).Scan(&user)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", &features.Error{Status: 403, Message: "Access changed."}
		}
		if err != nil {
			return "", err
		}
	}
	var duplicate bool
	if err := tx.QueryRow(ctx, "SELECT count(*),count(*) FILTER (WHERE lower(name)=lower($2))>0 FROM overline.servers WHERE workspace=$1", slug, name).Scan(&count, &duplicate); err != nil {
		return "", err
	}
	if issuer != "" && duplicate {
		return "", &features.Error{Status: 409, Message: "Server name already exists."}
	}
	if count >= limit {
		return "", &features.Error{Status: 409, Message: "This workspace has reached its server limit."}
	}
	id := uuid.NewString()
	var ticket any
	if strings.HasPrefix(key, "ovi_") {
		ticket = hash(key)
	}
	_, err := tx.Exec(ctx, "INSERT INTO overline.servers(workspace,id,name,token_hash,created,enrollment_digest) VALUES ($1,$2,$3,$4,$5,$6)", slug, id, name, hash(key), time.Now().UnixMilli(), ticket)
	return id, err
}
