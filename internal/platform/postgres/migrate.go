// Package postgres connects a subsystem to its own Postgres schema and applies
// its migrations. See docs/adr/0009-reach-postgres-with-pgx-and-sqlc.md.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/crc32"
	"io/fs"
	"log/slog"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

var (
	schemaName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	fileName   = regexp.MustCompile(`^[0-9]{4}_[a-z0-9]+(_[a-z0-9]+)*\.sql$`)
)

func checkSchema(schema string) error {
	switch {
	case !schemaName.MatchString(schema):
		return fmt.Errorf("schema %q: want a name like loot", schema)
	case strings.HasPrefix(schema, "pg_"):
		return fmt.Errorf("schema %q: the pg_ prefix belongs to Postgres", schema)
	case schema == "public":
		return fmt.Errorf("schema %q: a subsystem has a schema of its own", schema)
	}
	return nil
}

// checkFiles holds the files at the root of files to ADR 9, and returns how
// many there are. goose skips a file it cannot place and runs nothing from a
// file with no Up line, both in silence, so those are errors here.
func checkFiles(files fs.FS) (int, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return 0, fmt.Errorf("read migrations: %w", err)
	}
	// ReadDir sorts by name, and the number leads the name.
	var previous string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !fileName.MatchString(name) {
			return 0, fmt.Errorf("migration %s: want a name like 0001_snake_case.sql", name)
		}
		if previous != "" && previous[:4] == name[:4] {
			return 0, fmt.Errorf("migrations %s and %s share a number", previous, name)
		}
		previous = name
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return 0, fmt.Errorf("read migration %s: %w", name, err)
		}
		if err := checkBody(string(body)); err != nil {
			return 0, fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return len(entries), nil
}

func checkBody(body string) error {
	var up, down bool
	for line := range strings.Lines(body) {
		// goose reads an annotation in any case and with any spacing, such
		// as "--+goose down", so this reads it the same way.
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "--") || !strings.Contains(line, "+goose") {
			continue
		}
		line = strings.Replace(strings.ReplaceAll(line, "--", ""), "+goose", "", 1)
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "up":
			up = true
		case "down":
			down = true
		}
	}
	switch {
	case !up:
		return errors.New("want a -- +goose Up line before the SQL")
	case down:
		return errors.New("migrations only go forward, so remove the -- +goose Down section")
	}
	return nil
}

// Migrate brings schema up to date with the goose SQL files at the root of
// files, and creates the schema when it is missing. Each file runs once.
// Runners that start together take turns, and the later ones find nothing to
// do. The history is goose's table, goose_db_version, inside the schema.
func Migrate(ctx context.Context, dsn, schema string, files fs.FS) error {
	if err := checkSchema(schema); err != nil {
		return err
	}
	count, err := checkFiles(files)
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("migrate %s: %w", schema, err)
	}
	// goose names no schema, so its history table and every table a file
	// creates land in this one.
	cfg.RuntimeParams["search_path"] = schema
	db := stdlib.OpenDB(*cfg)
	defer func() { _ = db.Close() }()

	if err := createSchema(ctx, db, schema); err != nil {
		return fmt.Errorf("migrate %s: create the schema: %w", schema, err)
	}
	if count == 0 {
		// goose treats no files as an error. A subsystem with no tables yet
		// is not one.
		return nil
	}
	// goose's own lock ID is one for the whole database, so subsystems would
	// wait on each other. This one is the schema's. A runner that finds it
	// held asks again each second, for up to five minutes.
	locker, err := lock.NewPostgresSessionLocker(
		lock.WithLockID(int64(crc32.ChecksumIEEE([]byte("showrunner.migrate."+schema)))),
		lock.WithLockTimeout(1, 300),
	)
	if err != nil {
		return fmt.Errorf("migrate %s: %w", schema, err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("migrate %s: %w", schema, err)
	}
	results, err := provider.Up(ctx)
	// When a file fails, goose reports the ones before it inside the error.
	var partial *goose.PartialError
	if errors.As(err, &partial) {
		results = partial.Applied
		err = fmt.Errorf("%s: %w", partial.Failed.Source.Path, partial.Err)
	}
	for _, r := range results {
		slog.InfoContext(ctx, "applied a migration", "schema", schema, "file", r.Source.Path)
	}
	if err != nil {
		return fmt.Errorf("migrate %s: %w", schema, err)
	}
	return nil
}

// createSchema runs before goose takes its lock, so it takes one of its own:
// two sessions that create one schema at once can both pass IF NOT EXISTS,
// and the second then fails on the catalog's unique index.
func createSchema(ctx context.Context, db *sql.DB, schema string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "showrunner.schema."+schema)
	// IF NOT EXISTS is not enough: Postgres checks the right to create a
	// schema before it looks for one, and a subsystem's role may lack it.
	var exists bool
	if err == nil {
		err = tx.QueryRowContext(ctx, "SELECT to_regnamespace($1) IS NOT NULL", pgx.Identifier{schema}.Sanitize()).Scan(&exists)
	}
	if err == nil && !exists {
		_, err = tx.ExecContext(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize())
	}
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// Open returns a pool whose connections resolve bare table names to schema,
// and checks that the server answers.
func Open(ctx context.Context, dsn, schema string) (*pgxpool.Pool, error) {
	if err := checkSchema(schema); err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", schema, err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", schema, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("open %s: %w", schema, err)
	}
	return pool, nil
}
