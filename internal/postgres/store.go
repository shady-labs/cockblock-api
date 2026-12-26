package postgres

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct{ pool *pgxpool.Pool }

func Open(ctx context.Context, connectionURL, ca string) (*Store, error) {
	config, err := poolConfig(connectionURL, ca)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("could not initialize PostgreSQL pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("could not connect to PostgreSQL with verified TLS")
	}
	return &Store{pool: pool}, nil
}

func poolConfig(connectionURL, ca string) (*pgxpool.Config, error) {
	parsed, err := url.Parse(connectionURL)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Hostname() == "" || strings.Contains(parsed.Host, ",") {
		return nil, errors.New("provide a PostgreSQL connection URL")
	}
	// Keep TLS and pool policy under application control. Supabase's transaction
	// pooler does not require server-side prepared statements in this reader.
	parsed.RawQuery = "sslmode=verify-full"
	config, err := pgxpool.ParseConfig(parsed.String())
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	security := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: parsed.Hostname()}
	if ca != "" {
		security.RootCAs = x509.NewCertPool()
		if !security.RootCAs.AppendCertsFromPEM([]byte(strings.ReplaceAll(ca, "\\n", "\n"))) {
			return nil, errors.New("invalid PostgreSQL CA certificate")
		}
	}
	config.ConnConfig.TLSConfig = security
	config.ConnConfig.Fallbacks = nil
	config.ConnConfig.ConnectTimeout = 8 * time.Second
	config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	config.MaxConns = 5
	config.MinConns = 0
	config.MaxConnIdleTime = 15 * time.Second
	config.HealthCheckPeriod = 15 * time.Second
	return config, nil
}

func (s *Store) Close() { s.pool.Close() }

func hashCredential(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *Store) snapshot(ctx context.Context, read func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() {
		rollback, end := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer end()
		_ = tx.Rollback(rollback)
	}()
	if err := read(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FromPool shares a bounded connection pool across the API and worker.
func FromPool(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Pool exposes the existing verified pool to transaction-based handlers.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// CheckRuntime verifies the production role in a read-only transaction before
// alias promotion. No tenant data, challenge or heartbeat is modified.
func (s *Store) CheckRuntime(ctx context.Context) error {
	return s.snapshot(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var ready bool
		err := tx.QueryRow(ctx, `SELECT
   has_table_privilege('overline.runtime','UPDATE') AND
   has_table_privilege('overline.monitors','INSERT') AND
   has_table_privilege('overline.servers','UPDATE') AND
   NOT EXISTS (
     SELECT 1 FROM unnest(ARRAY['email_recipients','email_rules','email_targets','email_state','email_outbox','email_quota','email_limits']) AS t(name)
     CROSS JOIN unnest(ARRAY['SELECT','INSERT','UPDATE','DELETE']) AS p(op)
     WHERE NOT has_table_privilege('overline.'||t.name,p.op)
   ) AND
   has_table_privilege('overline.monitor_servers','SELECT') AND
   has_table_privilege('overline.monitor_servers','INSERT') AND
   has_table_privilege('overline.monitor_servers','DELETE') AND
   NOT has_table_privilege('overline.monitor_servers','UPDATE') AND
   has_table_privilege('overline.server_metrics','SELECT') AND has_table_privilege('overline.server_metrics','INSERT') AND
   has_table_privilege('overline.server_metrics','UPDATE') AND has_table_privilege('overline.server_metrics','DELETE') AND
   has_table_privilege('overline.device_requests','SELECT') AND
   has_table_privilege('overline.device_requests','INSERT') AND
   has_table_privilege('overline.device_requests','DELETE') AND
   has_table_privilege('overline.device_requests','UPDATE') AND
   has_column_privilege('overline.device_requests','callback_port','SELECT') AND
   has_column_privilege('overline.device_requests','machine_progress','UPDATE') AND
   has_column_privilege('overline.device_requests','monitor_target','INSERT') AND
   has_column_privilege('overline.device_requests','coverage_expected','UPDATE') AND
   has_column_privilege('overline.device_requests','coverage_monitor','UPDATE') AND
   has_column_privilege('overline.device_requests','coverage_failure','UPDATE') AND
   has_column_privilege('overline.device_requests','coverage_created','UPDATE') AND
   has_table_privilege('overline.assistant_events','SELECT') AND
   has_table_privilege('overline.assistant_events','INSERT') AND
   has_table_privilege('overline.assistant_events','DELETE') AND
   has_table_privilege('overline.assistant_plans','SELECT') AND
   has_table_privilege('overline.assistant_plans','INSERT') AND
   has_table_privilege('overline.assistant_plans','DELETE') AND
   has_table_privilege('overline.assistant_plans','UPDATE') AND
   has_table_privilege('overline.developer_keys','SELECT') AND
   has_table_privilege('overline.developer_keys','INSERT') AND
   has_table_privilege('overline.developer_keys','UPDATE') AND
   has_table_privilege('overline.developer_audit','SELECT') AND
   has_table_privilege('overline.developer_audit','INSERT') AND
   has_table_privilege('overline.developer_audit','DELETE') AND
   has_table_privilege('overline.deployments','SELECT') AND
   has_table_privilege('overline.deployments','INSERT') AND
   has_table_privilege('overline.deployments','DELETE') AND
   has_table_privilege('overline.app_sessions','INSERT') AND
   has_table_privilege('overline.outbox','UPDATE') AND
   has_table_privilege('overline.platform_admins','SELECT') AND
   NOT has_table_privilege('overline.platform_admins','INSERT') AND
   has_function_privilege('overline.change_admin(text,text,boolean)','EXECUTE')`).Scan(&ready)
		if err != nil {
			return err
		}
		if !ready {
			return errors.New("unexpected database grants")
		}
		return nil
	})
}

type WorkspaceAccess struct {
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	SelfServe bool   `json:"selfServe"`
}

var ErrUnknownWorkspace = errors.New("unknown workspace key")

func (s *Store) ResolveWorkspace(ctx context.Context, key string) (WorkspaceAccess, error) {
	var access WorkspaceAccess
	err := s.pool.QueryRow(ctx, "SELECT slug,name,self_serve FROM overline.workspaces WHERE token_hash=$1", hashCredential(key)).Scan(&access.Slug, &access.Name, &access.SelfServe)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnknownWorkspace
	}
	return access, err
}
