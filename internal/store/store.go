package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/great-magician-01/foundation/migrations"
)

var schemaPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

type Store struct {
	pool   *pgxpool.Pool
	schema string
	dsn    string
}

func Open(ctx context.Context, dsn, schema string) (*Store, error) {
	if !schemaPattern.MatchString(schema) {
		return nil, errors.New("invalid database schema identifier")
	}
	baseCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database config: %w", err)
	}

	adminConn, err := pgx.ConnectConfig(ctx, baseCfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	_, err = adminConn.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS "`+schema+`"`)
	if closeErr := adminConn.Close(ctx); err == nil && closeErr != nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("ensure database schema: %w", err)
	}

	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse pool config: %w", err)
	}
	poolCfg.MaxConns = 12
	poolCfg.MinConns = 1
	poolCfg.HealthCheckPeriod = time.Minute
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET search_path TO "`+schema+`"`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("create database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{pool: pool, schema: schema, dsn: dsn}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Migrate applies pending SQL migrations atomically per migration file and honors ctx cancellation.
func (s *Store) Migrate(ctx context.Context) error {
	u, err := url.Parse(s.dsn)
	if err != nil {
		return fmt.Errorf("parse migration dsn: %w", err)
	}
	q := u.Query()
	// Session-level GUCs apply even though golang-migrate's pgx driver uses context.Background() internally.
	q.Set("search_path", s.schema)
	q.Set("lock_timeout", "15000")
	q.Set("statement_timeout", "60000")
	u.RawQuery = q.Encode()
	migCfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return fmt.Errorf("parse migration config: %w", err)
	}
	sqlDB := stdlib.OpenDB(*migCfg)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(0)

	done := make(chan error, 1)
	go func() {
		done <- runMigrations(sqlDB, s.schema)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = sqlDB.Close()
		return fmt.Errorf("database migration canceled: %w", ctx.Err())
	}
}

func runMigrations(sqlDB *sql.DB, schema string) error {
	driver, err := migratepgx.WithInstance(sqlDB, &migratepgx.Config{
		MigrationsTable:       "schema_migrations",
		SchemaName:            schema,
		StatementTimeout:      60 * time.Second,
		MultiStatementEnabled: false,
	})
	if err != nil {
		_ = sqlDB.Close()
		return fmt.Errorf("create migration driver: %w", err)
	}
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		_ = driver.Close()
		return fmt.Errorf("create migration source: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		_ = driver.Close()
		return fmt.Errorf("create migrator: %w", err)
	}
	defer func() { _, _ = m.Close() }()

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		var dirtyErr migrate.ErrDirty
		if errors.As(err, &dirtyErr) {
			return fmt.Errorf("apply migrations: %w (version %d is marked dirty; inspect schema_migrations and resolve before restarting)", err, dirtyErr.Version)
		}
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

func timePtr(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}
