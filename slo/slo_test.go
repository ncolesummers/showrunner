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

	"github.com/OpenSLO/go-sdk/pkg/openslo"
	v1 "github.com/OpenSLO/go-sdk/pkg/openslo/v1"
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
		ext := filepath.Ext(path)
		switch strings.ToLower(ext) {
		case ".yaml":
			if ext != ".yaml" {
				errs = append(errs, fmt.Errorf("%s: use the lowercase .yaml extension", path))
				break
			}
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
	if err := openslosdk.Validate(objects...); err != nil {
		return err
	}
	return checkLayout(objects)
}

// checkLayout enforces the rules ADR 3 adds on top of OpenSLO: one SLO per
// file, with its indicators defined inline.
func checkLayout(objects []openslo.Object) error {
	if len(objects) != 1 {
		return fmt.Errorf("holds %d OpenSLO objects, want exactly one", len(objects))
	}
	if kind := objects[0].GetKind(); kind != openslo.KindSLO {
		return fmt.Errorf("holds a %s, want an SLO", kind)
	}

	var spec v1.SLOSpec
	switch slo := objects[0].(type) {
	case v1.SLO:
		spec = slo.Spec
	case *v1.SLO:
		spec = slo.Spec
	default:
		return fmt.Errorf("unsupported OpenSLO version %s", objects[0].GetVersion())
	}

	if spec.IndicatorRef != nil {
		return errors.New("spec.indicatorRef is not supported, define the indicator inline")
	}
	for i, objective := range spec.Objectives {
		if objective.IndicatorRef != nil {
			return fmt.Errorf("spec.objectives[%d].indicatorRef is not supported, define the indicator inline", i)
		}
	}
	return nil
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

const refSLO = `apiVersion: openslo/v1
kind: SLO
metadata:
  name: loot-delivery
spec:
  description: Earned boxes are openable within 5 s of entering a safe room.
  service: loot
  indicatorRef: loot-delivery-ratio
  timeWindow:
    - duration: 28d
      isRolling: true
  budgetingMethod: Occurrences
  objectives:
    - target: 0.99
`

const validService = `apiVersion: openslo/v1
kind: Service
metadata:
  name: loot
spec:
  description: Loot fulfillment.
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
			wantErr: "empty.yaml: no OpenSLO objects",
		},
		{
			name:    "yml extension",
			files:   map[string]string{"loot-delivery.yml": validSLO},
			wantErr: "loot-delivery.yml: rename to .yaml",
		},
		{
			name:    "uppercase extension",
			files:   map[string]string{"loot-delivery.YAML": validSLO},
			wantErr: "loot-delivery.YAML: use the lowercase .yaml extension",
		},
		{
			name: "two SLOs in one file",
			files: map[string]string{
				"all.yaml": validSLO + "---\n" + strings.Replace(validSLO, "name: loot-delivery\n", "name: feed-availability\n", 1),
			},
			wantErr: "holds 2 OpenSLO objects, want exactly one",
		},
		{
			name:    "an object that is not an SLO",
			files:   map[string]string{"loot.yaml": validService},
			wantErr: "holds a Service, want an SLO",
		},
		{
			name:    "indicator by reference",
			files:   map[string]string{"loot-delivery.yaml": refSLO},
			wantErr: "spec.indicatorRef is not supported",
		},
		{
			name:    "broken file in a subdirectory",
			files:   map[string]string{"loot/broken.yaml": "kind: [unclosed\n"},
			wantErr: filepath.Join("loot", "broken.yaml"),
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
