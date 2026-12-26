package identity

import "testing"

func TestVisitOperation(t *testing.T) {
	for _, tt := range []struct{ method, path, want string }{
		{"POST", "/api/monitors", "POST /monitors"},
		{"POST", "/api/links", "POST /links"},
		{"PATCH", "/api/servers/example-private-token/settings", "PATCH /servers"},
		{"DELETE", "/api/secret/target", "DELETE /other"},
		{"POST", "/api/monitors%2Fprivate", "POST /other"},
		{"POST", "/api/email-alerts/recipients", "POST /email-alerts/recipients"},
		{"DELETE", "/api/email-alerts/recipients/private", "DELETE /email-alerts/recipients"},
		{"PATCH", "/api/email-alerts/rules/private", "PATCH /email-alerts/rules"},
		{"POST", "/api/email-alerts/rules/private/test", "POST /email-alerts/rules/test"},
		{"POST", "/api/email-alerts/private", "POST /email-alerts"},
		{"unknown", "/api/monitors", "other"},
	} {
		if got := visitOperation(tt.method, tt.path); got != tt.want {
			t.Errorf("unexpected route class %q", got)
		}
	}
}
