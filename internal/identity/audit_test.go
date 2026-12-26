package identity

import "testing"

func TestVisitOperation(t *testing.T) {
	for _, tt := range []struct{ method, path, want string }{
		{"POST", "/api/monitors", "POST /monitors"},
		{"POST", "/api/links", "POST /links"},
		{"PATCH", "/api/servers/example-private-token/settings", "PATCH /servers"},
		{"DELETE", "/api/secret/target", "DELETE /other"},
		{"POST", "/api/monitors%2Fprivate", "POST /other"},
		{"unknown", "/api/monitors", "other"},
	} {
		if got := visitOperation(tt.method, tt.path); got != tt.want {
			t.Errorf("unexpected route class %q", got)
		}
	}
}
