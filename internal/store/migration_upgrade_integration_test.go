package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
)

func openV2MigrationDB(t *testing.T, dsn, schema string) *sql.DB {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	q.Set("lock_timeout", "15000")
	q.Set("statement_timeout", "60000")
	u.RawQuery = q.Encode()
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	return stdlib.OpenDB(*cfg)
}

func TestMigrationFromV2ToV3BackfillsWithIsolatedSchema(t *testing.T) {
	if os.Getenv("FOUNDATION_DB_TESTS") != "1" {
		t.Skip("set FOUNDATION_DB_TESTS=1")
	}
	_ = godotenv.Load("../../.env")
	schema := fmt.Sprintf("foundation_it_mig_%d", time.Now().UnixNano())
	t.Setenv("DB_SCHEMA", schema)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := Open(ctx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		conn, err := pgx.Connect(context.Background(), cfg.DSN())
		if err == nil {
			_, _ = conn.Exec(context.Background(), `DROP SCHEMA IF EXISTS "`+schema+`" CASCADE`)
			_ = conn.Close(context.Background())
		}
	})

	// First migrate ONLY to version 2 (pre-fix schema), seed legacy rows, then upgrade with Store.Migrate().
	v2DB := openV2MigrationDB(t, st.dsn, schema)
	func() {
		driver, err := migratepgx.WithInstance(v2DB, &migratepgx.Config{
			MigrationsTable: "schema_migrations", SchemaName: schema, MultiStatementEnabled: false, StatementTimeout: 30 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		src, err := iofs.New(migrations.FS, ".")
		if err != nil {
			_ = driver.Close()
			t.Fatal(err)
		}
		m, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
		if err != nil {
			_ = driver.Close()
			t.Fatal(err)
		}
		defer m.Close()
		if err := m.Migrate(2); err != nil {
			t.Fatalf("migrate to v2: %v", err)
		}
	}()

	var hasVersionNo bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'edition_versions' AND column_name = 'version_no')`).Scan(&hasVersionNo); err != nil || hasVersionNo {
		t.Fatalf("precondition: expected v2 schema without version_no, got %v err=%v", hasVersionNo, err)
	}

	legacyRunID := uuid.NewString()
	legacyGen1, legacyGen2 := uuid.NewString(), uuid.NewString()
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO daily_runs (id, edition_date, trigger, status, generation_id) VALUES ($1::uuid, '2026-12-26', 'scheduled', 'succeeded', $2::uuid)`, legacyRunID, legacyGen1); err != nil {
		t.Fatal(err)
	}
	var editionID string
	if err := st.pool.QueryRow(ctx, `INSERT INTO editions (id, edition_date) VALUES ($1, '2026-12-26') RETURNING id::text`, uuid.NewString()).Scan(&editionID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `INSERT INTO edition_versions (id, edition_id, status, payload) VALUES ($1::uuid, $2::uuid, 'published', '{}'::jsonb), ($3::uuid, $2::uuid, 'draft', '{}'::jsonb)`, legacyGen1, editionID, legacyGen2); err != nil {
		t.Fatal(err)
	}
	// Ensure second version has later created_at deterministically.
	if _, err := st.pool.Exec(ctx, `UPDATE edition_versions SET created_at = created_at + interval '1 minute' WHERE id = $1::uuid`, legacyGen2); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO follow_tasks (follow_run_id, follow_up_id, mode, selected_text, status, processed_at, ack_status, pulled_run_id)
		VALUES ('legacy-fr-1', 'legacy-fu-1', 'once', 'old text', 'completed', now(), 'queued', $1::uuid)`, legacyRunID); err != nil {
		t.Fatal(err)
	}
	// One pre-existing stuck 'sending' message from before upgrade.
	if _, err := st.pool.Exec(ctx, `
		INSERT INTO outbox_messages (id, kind, aggregate_id, dedupe_key, payload, status, attempts)
		VALUES ($1, 'edition_upload', $2, $3, '{}'::jsonb, 'sending', 1)`, uuid.NewString(), legacyGen1, "legacy-upload-key"); err != nil {
		t.Fatal(err)
	}

	// Upgrade to latest via production Store.Migrate (runs migrations 3 and 4 on the existing schema + rows).
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("upgrade Migrate to latest failed: %v", err)
	}

	var migVersion int
	var dirty bool
	if err := st.pool.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&migVersion, &dirty); err != nil || migVersion != 4 || dirty {
		t.Fatalf("schema_migrations = version %d dirty %v err=%v, want 4/false", migVersion, dirty, err)
	}
	var hasScopeTable bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'run_search_scopes')`).Scan(&hasScopeTable); err != nil || !hasScopeTable {
		t.Fatalf("expected run_search_scopes table after v4 migration, got %v err=%v", hasScopeTable, err)
	}
	for _, tc := range []struct{ table, col string }{{"categories", "search_topic"}, {"categories", "preferred_domains"}, {"run_candidates", "rrf_score"}} {
		var exists bool
		if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2)`, tc.table, tc.col).Scan(&exists); err != nil || !exists {
			t.Fatalf("expected v4 column %s.%s to exist, got %v err=%v", tc.table, tc.col, exists, err)
		}
	}
	var linked bool
	if err := st.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM run_follow_tasks WHERE run_id = $1::uuid AND follow_run_id = 'legacy-fr-1')`, legacyRunID).Scan(&linked); err != nil || !linked {
		t.Fatalf("expected legacy follow task backfilled into run_follow_tasks, got %v err=%v", linked, err)
	}
	var vn1, vn2 int64
	if err := st.pool.QueryRow(ctx, `SELECT version_no FROM edition_versions WHERE id = $1::uuid`, legacyGen1).Scan(&vn1); err != nil {
		t.Fatal(err)
	}
	if err := st.pool.QueryRow(ctx, `SELECT version_no FROM edition_versions WHERE id = $1::uuid`, legacyGen2).Scan(&vn2); err != nil {
		t.Fatal(err)
	}
	if vn1 != 1 || vn2 != 2 {
		t.Fatalf("expected version_no backfill 1,2 in created_at order, got %d,%d", vn1, vn2)
	}
	// Stale sending row older than cutoff is recoverable; outbox status CHECK allows 'skipped'.
	if _, err := st.pool.Exec(ctx, `UPDATE outbox_messages SET updated_at = now() - interval '2 hours' WHERE dedupe_key = 'legacy-upload-key'`); err != nil {
		t.Fatal(err)
	}
	if n, err := st.RecoverStaleOutbox(ctx, time.Now().Add(-time.Minute)); err != nil || n != 1 {
		t.Fatalf("expected stale legacy sending recovered, got n=%d err=%v", n, err)
	}
	if err := st.pool.QueryRow(ctx, `UPDATE outbox_messages SET status = 'skipped' WHERE dedupe_key = 'legacy-upload-key' RETURNING status`).Scan(new(string)); err != nil {
		t.Fatalf("outbox status CHECK should allow skipped after upgrade: %v", err)
	}
}
