package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type DeveloperAccess struct {
	WorkspaceAccess
	Scopes               []string
	Client, KeyID, Actor string
}

var ErrDeveloperRateLimit = errors.New("developer key rate limit exceeded")

// AuthorizeDeveloper serializes requests per credential across serverless instances.
// The caller supplies only a normalized operation, never a URL, token or request data.
func (s *Store) AuthorizeDeveloper(ctx context.Context, token, operation string) (DeveloperAccess, error) {
	var access DeveloperAccess
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id string
		var calls int
		now := time.Now().UnixMilli()
		err := tx.QueryRow(ctx, `UPDATE overline.developer_keys k
   SET window_start=CASE WHEN window_start<=$2::bigint-60000 THEN $2 ELSE window_start END,
       requests=CASE WHEN window_start<=$2::bigint-60000 THEN 1 ELSE LEAST(requests+1,121) END,
       last_used=$2
   FROM overline.workspaces w, overline.app_users u
   WHERE k.token_hash=$1 AND k.workspace=w.slug AND k.issuer=u.id AND NOT u.suspended
     AND k.revoked IS NULL AND k.expires>$2
   RETURNING k.id,k.client,k.issuer,k.scopes,k.requests,w.slug,w.name,w.self_serve`,
			hashCredential(token), now).Scan(&id, &access.Client, &access.Actor, &access.Scopes, &calls, &access.Slug, &access.Name, &access.SelfServe)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownWorkspace
		}
		if err != nil {
			return err
		}
		access.KeyID = id
		if calls > 120 {
			return ErrDeveloperRateLimit
		}
		if err = AuditDeveloper(ctx, tx, access.Slug, id, operation, now); err != nil {
			return err
		}
		if calls%50 == 1 {
			_, err = tx.Exec(ctx, `DELETE FROM overline.developer_audit WHERE workspace=$1 AND id IN (
   SELECT id FROM overline.developer_audit WHERE workspace=$1 ORDER BY created DESC,id OFFSET 1000)`, access.Slug)
		}
		return err
	})
	return access, err
}

func AuditDeveloper(ctx context.Context, tx pgx.Tx, slug, id, action string, now int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO overline.developer_audit(workspace,id,key_id,action,created)
   VALUES($1,$2,$3,$4,$5)`, slug, uuid.NewString(), id, action, now)
	return err
}

const DeploymentHistory = `SELECT id, environment, commit_ref AS "commit",created FROM overline.deployments
 WHERE workspace=$1 ORDER BY created DESC,id LIMIT 500`
