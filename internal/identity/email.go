package identity

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/shady-labs/cockblock-api/internal/apihttp"
)

// A verification capability confirms one inbox only. It never signs a user
// in, grants workspace access or enables a rule. Link scanners only GET /app.
func (h *handler) confirmEmail(w http.ResponseWriter, r *http.Request) error {
	if r.Method != "POST" || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Origin")) != 1 {
		return missing
	}
	raw, err := requestBody(r, 256)
	if err != nil {
		return err
	}
	var data map[string]string
	invalid := fail(400, "This verification link is invalid or has expired. Request a new email.")
	if json.Unmarshal(raw, &data) != nil || len(data) != 1 || !validToken.MatchString(data["token"]) {
		return invalid
	}
	tag, err := h.pool.Exec(r.Context(), `UPDATE overline.email_recipients
 SET verified=true,token_hash=NULL,expires=NULL WHERE NOT verified AND token_hash=$1 AND expires>$2`, digest(data["token"]), time.Now().UnixMilli())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return invalid
	}
	apihttp.DashboardJSON(w, 200, object{"ok": true})
	return nil
}
