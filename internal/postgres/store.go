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

	"github.com/shady-labs/cockblock-api/internal/monitorapi"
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

func (s *Store) ReadWorkspace(ctx context.Context, key string, read func(monitorapi.WorkspaceReader) error) error {
	return s.readScoped(ctx, read, "SELECT slug FROM overline.workspaces WHERE token_hash=$1", hashCredential(key))
}

func (s *Store) ReadDashboard(ctx context.Context, token string, now int64, read func(monitorapi.WorkspaceReader) error) error {
	return s.readScoped(ctx, read, `
		SELECT s.workspace FROM overline.app_sessions s
		JOIN overline.app_users u ON u.id=s.user_id AND NOT u.suspended
		JOIN overline.workspaces w ON w.slug=s.workspace
		WHERE s.token_hash=$1 AND s.expires>$2`, hashCredential(token), now)
}

func hashCredential(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *Store) readScoped(ctx context.Context, read func(monitorapi.WorkspaceReader) error, query string, args ...any) error {
	return s.snapshot(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var workspace string
		err := tx.QueryRow(ctx, query, args...).Scan(&workspace)
		if errors.Is(err, pgx.ErrNoRows) {
			return monitorapi.ErrUnauthorized
		}
		if err != nil {
			return err
		}
		return read(reader{ctx: ctx, tx: tx, workspace: workspace})
	})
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
