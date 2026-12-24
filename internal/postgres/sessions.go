package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
)

func (s *Store) DashboardSession(ctx context.Context, token string, now int64) (session *monitorapi.Session, err error) {
	err = s.snapshot(ctx, func(ctx context.Context, tx pgx.Tx) error {
		current := monitorapi.Session{Workspaces: make([]monitorapi.WorkspaceLink, 0)}
		var userID string
		err := tx.QueryRow(ctx, `SELECT s.user_id,u.name,w.slug,w.name,w.self_serve,
			EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id)
			FROM overline.app_sessions s
			JOIN overline.app_users u ON u.id=s.user_id AND NOT u.suspended
			JOIN overline.workspaces w ON w.slug=s.workspace
			WHERE s.token_hash=$1 AND s.expires>$2`, hashCredential(token), now).
			Scan(&userID, &current.User.Name, &current.Workspace.Slug, &current.Workspace.Name,
				&current.Workspace.Pilot, &current.Admin)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT w.slug,w.name FROM overline.app_members m
			JOIN overline.workspaces w ON w.slug=m.workspace WHERE m.user_id=$1 ORDER BY m.joined,w.slug`, userID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item monitorapi.WorkspaceLink
			if err := rows.Scan(&item.Slug, &item.Name); err != nil {
				return err
			}
			current.Workspaces = append(current.Workspaces, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		session = &current
		return nil
	})
	return session, err
}
