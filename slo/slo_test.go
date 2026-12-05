// Package slo_test validates the OpenSLO files in this directory. See ADR 3.
package slo_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OpenSLO/go-sdk/pkg/openslosdk"
)

// validateDir returns an error naming every file under dir that is not a
// valid OpenSLO document.
func validateDir(dir string) error {
	var errs []error

	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		switch filepath.Ext(path) {
		case ".yaml":
			if err := validateFile(path); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", path, err))
			}
		case ".yml":
			errs = append(errs, fmt.Errorf("%s: rename to .yaml", path))
		}
		return nil
	})

	return errors.Join(append(errs, walkErr)...)
}

func validateFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	objects, err := openslosdk.Decode(bytes.NewReader(content), openslosdk.FormatYAML)
	if err != nil {
		return err
	}
	if len(objects) == 0 {
		return errors.New("no OpenSLO objects")
	}
	return openslosdk.Validate(objects...)
}

func TestRepoFiles(t *testing.T) {
	t.Parallel()

	if err := validateDir("."); err != nil {
		t.Fatalf("invalid OpenSLO file:\n%v", err)
	}
}

const validSLO = `apiVersion: openslo/v1
kind: SLO
metadata:
  name: loot-delivery
spec:
  description: Earned boxes are openable within 5 s of entering a safe room.
  service: loot
  indicator:
    metadata:
      name: loot-delivery-ratio
    spec:
      ratioMetric:
        counter: true
        good:
          metricSource:
            type: clickhouse
            spec:
              query: SELECT count() FROM events WHERE open_delay_ms <= 5000
        total:
          metricSource:
            type: clickhouse
            spec:
              query: SELECT count() FROM events
  timeWindow:
    - duration: 28d
      isRolling: true
  budgetingMethod: Occurrences
  objectives:
    - target: 0.99
`

func TestValidateDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		files   map[string]string
		wantErr string // substring of the error; empty means no error
	}{
		{name: "no files", files: nil},
		{name: "valid file", files: map[string]string{"loot-delivery.yaml": validSLO}},
		{name: "other files are ignored", files: map[string]string{"README.md": "not yaml: ["}},
		{
			name:    "does not parse",
			files:   map[string]string{"broken.yaml": "apiVersion: openslo/v1\nkind: SLO\nmetadata: [unclosed\n"},
			wantErr: "broken.yaml",
		},
		{
			name:    "parses but fails validation",
			files:   map[string]string{"broken.yaml": strings.Replace(validSLO, "target: 0.99", "target: 99", 1)},
			wantErr: "spec.objectives[0].target",
		},
		{
			name:    "unknown field",
			files:   map[string]string{"broken.yaml": validSLO + "bogus: true\n"},
			wantErr: "bogus",
		},
		{
			name:    "empty file",
			files:   map[string]string{"empty.yaml": ""},
			wantErr: "empty.yaml",
		},
		{
			name:    "yml extension",
			files:   map[string]string{"loot-delivery.yml": validSLO},
			wantErr: "loot-delivery.yml",
		},
		{
			name:    "broken file in a subdirectory",
			files:   map[string]string{"loot/broken.yaml": "kind: [unclosed\n"},
			wantErr: "broken.yaml",
		},
		{
			name: "one broken file among valid ones",
			files: map[string]string{
				"a.yaml": validSLO,
				"b.yaml": "kind: [unclosed\n",
			},
			wantErr: "b.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for name, content := range tt.files {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			err := validateDir(dir)

			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("validateDir() = %v, want nil", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("validateDir() = nil, want an error containing %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Fatalf("validateDir() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}
