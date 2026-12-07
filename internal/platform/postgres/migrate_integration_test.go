//go:build integration

package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
)

// localDSN names the Postgres of the local stack, with the development
// credentials in compose.yaml. They are not secrets. The port comes from the
// environment when it is set there, as Compose resolves it, and from
// ports.env otherwise.
func localDSN(t *testing.T) string {
	t.Helper()
	port := os.Getenv("POSTGRES_PORT")
	if port == "" {
		content, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "local", "ports.env"))
		if err != nil {
			t.Fatalf("read ports.env: %v", err)
		}
		for line := range strings.SplitSeq(string(content), "\n") {
			if v, ok := strings.CutPrefix(line, "POSTGRES_PORT="); ok {
				port = strings.TrimSpace(v)
			}
		}
	}
	if port == "" {
		t.Fatal("ports.env has no POSTGRES_PORT")
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword("showrunner", "showrunner"),
		Host:   net.JoinHostPort("127.0.0.1", port),
		Path:   "/showrunner",
	}
	return u.String()
}

// newSchema returns a schema name no other test or run uses, and drops the
// schema when the test ends. The stack keeps its data across make down, so a
// fixed name would find the tables of an earlier run. See ADR 9.
func newSchema(t *testing.T, dsn string) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random bytes: %v", err)
	}
	schema := "test_" + hex.EncodeToString(b)
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Errorf("connect to drop %s: %v", schema, err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("drop %s: %v", schema, err)
		}
	})
	return schema
}

// query runs sql through a pool that Open gives the schema, and scans one
// value. So every assertion also checks the pool's search_path.
func query[T any](t *testing.T, dsn, schema, sql string, args ...any) T {
	t.Helper()
	pool, err := Open(t.Context(), dsn, schema)
	if err != nil {
		t.Fatalf("Open: %v. Is the stack up? Run make up", err)
	}
	defer pool.Close()
	var got T
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&got); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return got
}

// applied returns the versions in the schema's goose history, in the order
// they ran. goose keeps a row for version 0 of its own, which is left out.
func applied(t *testing.T, dsn, schema string) string {
	t.Helper()
	return query[string](t, dsn, schema,
		"SELECT coalesce(string_agg(version_id::text, ' ' ORDER BY id), '') FROM goose_db_version WHERE version_id > 0")
}

var twoFiles = fstest.MapFS{
	"0001_boxes.sql": file(up + "CREATE TABLE boxes (id uuid PRIMARY KEY DEFAULT uuidv7(), tier text NOT NULL);"),
	// Two statements, to show a file is not limited to one.
	"0002_boxes_opened.sql": file(up + "ALTER TABLE boxes ADD COLUMN opened_at timestamptz;\nCREATE INDEX boxes_unopened ON boxes (tier) WHERE opened_at IS NULL;"),
}

func TestMigrateAppliesFilesInOrderAndOnce(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)

	for run := range 2 {
		if err := Migrate(t.Context(), dsn, schema, twoFiles); err != nil {
			t.Fatalf("Migrate, run %d: %v. Is the stack up? Run make up", run, err)
		}
	}

	if got := applied(t, dsn, schema); got != "1 2" {
		t.Errorf("history: got versions %q, want 1 2: both files once, in order", got)
	}
	// The table name has no schema: the pool's search_path finds it.
	if got := query[string](t, dsn, schema, "INSERT INTO boxes (tier) VALUES ('gold') RETURNING tier"); got != "gold" {
		t.Errorf("insert into boxes: got %q, want gold", got)
	}
	if got := query[string](t, dsn, schema, "SELECT table_schema FROM information_schema.columns WHERE table_name = 'boxes' AND column_name = 'opened_at' AND table_schema = current_schema()"); got != schema {
		t.Errorf("boxes.opened_at is in schema %q, want %q", got, schema)
	}
}

// Every replica of a service migrates when it starts, so several runners can
// meet on one schema.
func TestMigrateRunsOnceUnderConcurrency(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { errs[i] = Migrate(t.Context(), dsn, schema, twoFiles) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("runner %d: %v", i, err)
		}
	}
	if got := applied(t, dsn, schema); got != "1 2" {
		t.Errorf("history: got versions %q, want 1 2", got)
	}
}

func TestMigrateRollsBackAFailedFile(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)
	files := fstest.MapFS{
		"0001_boxes.sql": twoFiles["0001_boxes.sql"],
		// The second statement fails, after the first created a table.
		"0002_broken.sql": file(up + "CREATE TABLE half ();\nCREATE TABLE half ();"),
	}

	err := Migrate(t.Context(), dsn, schema, files)
	if err == nil || !strings.Contains(err.Error(), "0002_broken.sql") {
		t.Fatalf("Migrate: got error %v, want one naming 0002_broken.sql", err)
	}
	if got := applied(t, dsn, schema); got != "1" {
		t.Errorf("history: got versions %q, want only 1", got)
	}
	if got := query[bool](t, dsn, schema, "SELECT to_regclass('half') IS NULL"); !got {
		t.Error("table half exists, want the failed file to leave nothing")
	}
}

// Two branches can each add a file, and the one that merges second can hold
// the lower number.
func TestMigrateRejectsAFileBelowTheAppliedVersion(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)
	third := fstest.MapFS{"0001_boxes.sql": twoFiles["0001_boxes.sql"], "0003_tiers.sql": file(up + "CREATE TABLE tiers ();")}
	if err := Migrate(t.Context(), dsn, schema, third); err != nil {
		t.Fatalf("Migrate: %v. Is the stack up? Run make up", err)
	}
	late := fstest.MapFS{
		"0001_boxes.sql":        twoFiles["0001_boxes.sql"],
		"0002_boxes_opened.sql": twoFiles["0002_boxes_opened.sql"],
		"0003_tiers.sql":        third["0003_tiers.sql"],
	}

	err := Migrate(t.Context(), dsn, schema, late)
	if err == nil || !strings.Contains(err.Error(), "out-of-order") {
		t.Errorf("Migrate: got error %v, want one about an out-of-order migration", err)
	}
	if got := applied(t, dsn, schema); got != "1 3" {
		t.Errorf("history: got versions %q, want 1 3", got)
	}
}

// During a rollout or a rollback, an older binary starts against a schema
// that a newer one migrated.
func TestMigrateAcceptsASchemaAheadOfTheFiles(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)
	if err := Migrate(t.Context(), dsn, schema, twoFiles); err != nil {
		t.Fatalf("Migrate: %v. Is the stack up? Run make up", err)
	}
	older := fstest.MapFS{"0001_boxes.sql": twoFiles["0001_boxes.sql"]}

	if err := Migrate(t.Context(), dsn, schema, older); err != nil {
		t.Errorf("Migrate with the older files: %v", err)
	}
	if got := applied(t, dsn, schema); got != "1 2" {
		t.Errorf("history: got versions %q, want 1 2", got)
	}
}

// goose runs a file marked NO TRANSACTION outside one, which CREATE INDEX
// CONCURRENTLY needs.
func TestMigrateRunsAFileOutsideATransaction(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)
	files := fstest.MapFS{
		"0001_boxes.sql":      twoFiles["0001_boxes.sql"],
		"0002_boxes_tier.sql": file("-- +goose NO TRANSACTION\n" + up + "CREATE INDEX CONCURRENTLY boxes_tier ON boxes (tier);"),
	}

	if err := Migrate(t.Context(), dsn, schema, files); err != nil {
		t.Fatalf("Migrate: %v. Is the stack up? Run make up", err)
	}
	if got := query[bool](t, dsn, schema, "SELECT to_regclass('boxes_tier') IS NOT NULL"); !got {
		t.Error("index boxes_tier is missing")
	}
}

// After #129 a subsystem connects as a role that owns its schema and cannot
// create one. CREATE SCHEMA IF NOT EXISTS checks that right before it looks
// for the schema, so Migrate must not run it when the schema is there.
func TestMigrateNeedsNoRightToCreateAnExistingSchema(t *testing.T) {
	t.Parallel()
	admin := localDSN(t)
	schema := newSchema(t, admin)
	role := schema + "_role"

	ctx := context.WithoutCancel(t.Context())
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("connect: %v. Is the stack up? Run make up", err)
	}
	t.Cleanup(func() {
		// Runs before newSchema's cleanup, so the role still owns the schema.
		for _, sql := range []string{"DROP SCHEMA IF EXISTS " + schema + " CASCADE", "DROP ROLE IF EXISTS " + role} {
			if _, err := conn.Exec(ctx, sql); err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
		_ = conn.Close(ctx)
	})
	for _, sql := range []string{
		"CREATE ROLE " + role + " LOGIN PASSWORD 'test'",
		"CREATE SCHEMA " + schema + " AUTHORIZATION " + role,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("parse the DSN: %v", err)
	}
	u.User = url.UserPassword(role, "test")

	if err := Migrate(t.Context(), u.String(), schema, twoFiles); err != nil {
		t.Fatalf("Migrate as the schema's owner: %v", err)
	}
	if got := applied(t, admin, schema); got != "1 2" {
		t.Errorf("history: got versions %q, want 1 2", got)
	}
}

// A subsystem with no tables yet still gets its schema.
func TestMigrateCreatesTheSchemaWithNoFiles(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	schema := newSchema(t, dsn)

	if err := Migrate(t.Context(), dsn, schema, fstest.MapFS{}); err != nil {
		t.Fatalf("Migrate: %v. Is the stack up? Run make up", err)
	}
	if got := query[string](t, dsn, schema, "SELECT current_schema()"); got != schema {
		t.Errorf("current_schema: got %q, want %q", got, schema)
	}
}

// Two subsystems can share a binary and a database, and each keeps its own
// history in its own schema.
func TestMigrateKeepsAHistoryPerSchema(t *testing.T) {
	t.Parallel()
	dsn := localDSN(t)
	loot, crawlers := newSchema(t, dsn), newSchema(t, dsn)
	visits := fstest.MapFS{"0001_visits.sql": file(up + "CREATE TABLE visits (id uuid PRIMARY KEY);")}

	if err := Migrate(t.Context(), dsn, loot, twoFiles); err != nil {
		t.Fatalf("Migrate loot: %v. Is the stack up? Run make up", err)
	}
	if err := Migrate(t.Context(), dsn, crawlers, visits); err != nil {
		t.Fatalf("Migrate crawlers: %v", err)
	}

	if got := applied(t, dsn, loot); got != "1 2" {
		t.Errorf("loot history: got versions %q, want 1 2", got)
	}
	if got := applied(t, dsn, crawlers); got != "1" {
		t.Errorf("crawlers history: got versions %q, want 1", got)
	}
	// Neither pool sees the other's table by its bare name.
	if got := query[bool](t, dsn, crawlers, "SELECT to_regclass('boxes') IS NULL"); !got {
		t.Error("the crawlers pool resolves boxes, want only its own schema on the search_path")
	}
}
