package postgresread

import (
	"crypto/tls"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPoolCannotDisableVerification(t *testing.T) {
	config, err := poolConfig("postgresql://runtime@example.org:6543/overline?sslmode=disable&pool_max_conns=200", "")
	if err != nil {
		t.Fatal(err)
	}
	secure := config.ConnConfig.TLSConfig
	if secure == nil || secure.InsecureSkipVerify || secure.ServerName != "example.org" || secure.MinVersion < tls.VersionTLS12 {
		t.Fatal("PostgreSQL requires certificate and hostname verification")
	}
	if len(config.ConnConfig.Fallbacks) != 0 || config.MaxConns != 5 || config.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeExec {
		t.Fatal("expected bounded transaction-pooler compatible connections")
	}
	if _, err := poolConfig("postgresql://runtime@example.org:6543/overline", "invalid CA"); err == nil {
		t.Fatal("invalid CA should fail closed")
	}
}
