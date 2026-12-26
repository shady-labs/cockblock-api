package identity

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Persist route classes only. Unknown methods, identifiers and path suffixes
// can contain credentials, even for a request the feature router rejects.
func visitOperation(method, path string) string {
	switch method {
	case "POST", "PATCH", "PUT", "DELETE":
	default:
		return "other"
	}
	resource, _, _ := strings.Cut(strings.TrimPrefix(path, "/api/"), "/")
	switch resource {
	case "email-alerts":
		switch {
		case strings.HasPrefix(path, "/api/email-alerts/rules/") && strings.HasSuffix(path, "/test"):
			return method + " /email-alerts/rules/test"
		case path == "/api/email-alerts/rules" || strings.HasPrefix(path, "/api/email-alerts/rules/"):
			return method + " /email-alerts/rules"
		case path == "/api/email-alerts/recipients" || strings.HasPrefix(path, "/api/email-alerts/recipients/"):
			return method + " /email-alerts/recipients"
		}
		return method + " /email-alerts"
	case "deployments", "monitors", "status-page", "incidents", "webhooks", "deliveries", "servers", "infrastructure", "links":
		return method + " /" + resource
	default:
		return method + " /other"
	}
}

// A rejected admin transaction has rolled back. Resolve a live session again
// and retain only identifiers matched to database records. Never retain a
// caller-supplied visit ID, target, operation string, request body or error.
func (h *handler) auditDenial(ctx context.Context, token string, input object, workspaceVisit bool) error {
	action, _ := input["action"].(string)
	target, _ := input["target"].(string)
	kind := "platform"
	switch action {
	case "suspend", "restore", "revoke", "grant-admin", "revoke-admin":
		kind = "user"
	case "policy", "enter":
		kind = "workspace"
	case "capacity", "exit":
	default:
		action = "admin access"
		if workspaceVisit {
			action = "workspace request"
		}
	}
	_, err := h.pool.Exec(ctx, `INSERT INTO overline.admin_audit(id, actor, action, target, detail, created, decision)
 SELECT $1,s.user_id,$2,
 CASE $3::text
   WHEN 'user' THEN coalesce((SELECT id FROM overline.app_users WHERE id=$4),'unknown')
   WHEN 'workspace' THEN coalesce((SELECT slug FROM overline.workspaces WHERE slug=$4),'unknown')
   ELSE 'platform'
 END, 'Denied', $5, 'deny'
 FROM overline.app_sessions s WHERE s.token_hash=$6 AND s.expires>$5`,
		uuid.NewString(), action, kind, target, time.Now().UnixMilli(), digest(token))
	return err
}
