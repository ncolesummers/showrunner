package postgres

import (
	"strings"
	"testing"
	"testing/fstest"
)

// up opens a goose SQL file.
const up = "-- +goose Up\n"

func file(body string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(body)} }

func TestCheckFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		files   fstest.MapFS
		want    int
		wantErr string
	}{
		{
			name:  "two files",
			files: fstest.MapFS{"0002_boxes_opened.sql": file(up + "b"), "0001_boxes.sql": file(up + "a")},
			want:  2,
		},
		{
			name:  "a file that runs outside a transaction",
			files: fstest.MapFS{"0001_boxes.sql": file("-- +goose NO TRANSACTION\n" + up + "a")},
			want:  1,
		},
		{
			name:  "no files",
			files: fstest.MapFS{},
		},
		{
			name:    "two files share a number",
			files:   fstest.MapFS{"0001_boxes.sql": file(up + "a"), "0001_visits.sql": file(up + "b")},
			wantErr: "0001_boxes.sql and 0001_visits.sql share a number",
		},
		{
			name:    "number too short",
			files:   fstest.MapFS{"1_boxes.sql": file("a")},
			wantErr: "1_boxes.sql: want a name like 0001_snake_case.sql",
		},
		{
			name:    "name not snake case",
			files:   fstest.MapFS{"0001-Boxes.sql": file("a")},
			wantErr: "0001-Boxes.sql: want a name like 0001_snake_case.sql",
		},
		{
			name:    "a down file",
			files:   fstest.MapFS{"0001_boxes.down.sql": file("a")},
			wantErr: "0001_boxes.down.sql: want a name like 0001_snake_case.sql",
		},
		{
			name:    "a file that is not sql",
			files:   fstest.MapFS{"0001_boxes.sql": file(up + "a"), "README.md": file("b")},
			wantErr: "README.md: want a name like 0001_snake_case.sql",
		},
		{
			name:    "a directory",
			files:   fstest.MapFS{"old/0001_boxes.sql": file("a")},
			wantErr: "old: want a name like 0001_snake_case.sql",
		},
		{
			name:    "no up line",
			files:   fstest.MapFS{"0001_boxes.sql": file("CREATE TABLE boxes ();")},
			wantErr: "0001_boxes.sql: want a -- +goose Up line before the SQL",
		},
		{
			// goose reads an annotation in any case and with any spacing.
			name:  "an up line as goose also reads it",
			files: fstest.MapFS{"0001_boxes.sql": file("--+goose up\na")},
			want:  1,
		},
		{
			name:    "a down section in lower case",
			files:   fstest.MapFS{"0001_boxes.sql": file(up + "a\n--  +goose down\nb")},
			wantErr: "0001_boxes.sql: migrations only go forward",
		},
		{
			name:    "a down section",
			files:   fstest.MapFS{"0001_boxes.sql": file(up + "a\n-- +goose Down\nb")},
			wantErr: "0001_boxes.sql: migrations only go forward",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := checkFiles(tt.files)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("checkFiles: got error %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkFiles: %v", err)
			}
			if got != tt.want {
				t.Errorf("checkFiles: got %d files, want %d", got, tt.want)
			}
		})
	}
}

// A bad schema name or a bad file fails before anything is dialed, so these
// run with no network. The DSN names a port nothing listens on.
func TestRejectsBeforeConnecting(t *testing.T) {
	t.Parallel()
	const dsn = "postgres://nobody@127.0.0.1:1/none"
	good := fstest.MapFS{"0001_boxes.sql": file(up + "CREATE TABLE boxes ();")}
	tests := []struct {
		name    string
		schema  string
		files   fstest.MapFS
		wantErr string
	}{
		{name: "empty schema", schema: "", files: good, wantErr: `schema "": want a name like loot`},
		{name: "upper case", schema: "Loot", files: good, wantErr: `schema "Loot": want a name like loot`},
		{name: "an injection", schema: `loot"; DROP SCHEMA public; --`, files: good, wantErr: "want a name like loot"},
		{name: "a reserved prefix", schema: "pg_loot", files: good, wantErr: `schema "pg_loot": the pg_ prefix belongs to Postgres`},
		{name: "public", schema: "public", files: good, wantErr: `schema "public": a subsystem has a schema of its own`},
		{name: "a bad file", schema: "loot", files: fstest.MapFS{"boxes.sql": file(up + "a")}, wantErr: "boxes.sql: want a name like 0001_snake_case.sql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := Migrate(t.Context(), dsn, tt.schema, tt.files)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Migrate: got error %v, want one containing %q", err, tt.wantErr)
			}
			if tt.name == "a bad file" {
				return
			}
			pool, err := Open(t.Context(), dsn, tt.schema)
			if err == nil {
				pool.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Open: got error %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
