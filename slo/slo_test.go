// Package slo_test validates the OpenSLO files in this directory. See ADR 3.
package slo_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/OpenSLO/go-sdk/pkg/openslo"
	"github.com/OpenSLO/go-sdk/pkg/openslosdk"
	"go.yaml.in/yaml/v2"
)

// validateDir returns an error naming every file under dir that is not a
// valid OpenSLO document. Dotfiles and dot directories are skipped.
func validateDir(dir string) error {
	var errs []error

	walkErr := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// WalkDir does not follow symlinks, so an SLO behind one would never
		// be validated.
		if d.Type()&fs.ModeSymlink != 0 {
			errs = append(errs, fmt.Errorf("%s: is a symlink, and slo/ holds only regular files", path))
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if err := checkFile(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
		return nil
	})

	return errors.Join(append(errs, walkErr)...)
}

// checkFile validates path if it is an OpenSLO file. Besides those, slo/
// holds only the Go test that checks them and Markdown.
func checkFile(path string) error {
	ext := filepath.Ext(path)
	switch {
	case ext == ".yaml":
		return validateFile(path)
	case ext == ".go", ext == ".md":
		return nil
	case strings.EqualFold(ext, ".yaml"):
		return errors.New("use the lowercase .yaml extension")
	case strings.EqualFold(ext, ".yml"):
		return errors.New("rename to .yaml")
	default:
		return errors.New("not an OpenSLO file, so it does not belong in slo/")
	}
}

func validateFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	// The SDK's YAML decoder keeps the last of two duplicate keys, so a
	// strict pass runs first to reject them.
	docs, err := decodeStrict(content)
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
	if err := checkLayout(objects); err != nil {
		return err
	}
	if err := checkInline(docs); err != nil {
		return err
	}
	return checkQueries(docs)
}

func decodeStrict(content []byte) ([]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(content))
	dec.SetStrict(true)
	var docs []any
	for {
		var doc any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		if doc == nil {
			return nil, errors.New("holds an empty YAML document")
		}
		docs = append(docs, doc)
	}
}

// checkLayout enforces the first rule ADR 3 adds on top of OpenSLO: one
// openslo/v1 SLO per file.
func checkLayout(objects []openslo.Object) error {
	if len(objects) != 1 {
		return fmt.Errorf("holds %d OpenSLO objects, want exactly one", len(objects))
	}
	if kind := objects[0].GetKind(); kind != openslo.KindSLO {
		return fmt.Errorf("holds a %s, want an SLO", kind)
	}
	if version := objects[0].GetVersion(); version != openslo.VersionV1 {
		return fmt.Errorf("is %s, want %s", version, openslo.VersionV1)
	}
	return nil
}

// checkInline enforces the second rule: the file stands alone. Every OpenSLO
// reference to another object is a key ending in "Ref", such as indicatorRef
// or alertPolicyRef, so this walks the raw document and not the SDK's types,
// and still catches a reference kind that a later OpenSLO version adds.
func checkInline(docs []any) error {
	var refs []string
	for _, doc := range docs {
		refs = append(refs, findRefs(doc, "")...)
	}
	slices.Sort(refs)
	errs := make([]error, 0, len(refs))
	for _, ref := range refs {
		errs = append(errs, fmt.Errorf("%s is not supported, define the object inline", ref))
	}
	return errors.Join(errs...)
}

// findRefs returns the path of every key under node that ends in "Ref". It
// skips the free-form labels and annotations under any metadata, where a key
// like gitRef is a user's name and not an OpenSLO reference.
func findRefs(node any, path string) []string {
	var found []string
	switch n := node.(type) {
	case map[any]any:
		for k, v := range n {
			key := fmt.Sprint(k)
			child := key
			if path != "" {
				child = path + "." + key
			}
			if (key == "labels" || key == "annotations") && (path == "metadata" || strings.HasSuffix(path, ".metadata")) {
				continue
			}
			if strings.HasSuffix(key, "Ref") {
				found = append(found, child)
			}
			found = append(found, findRefs(v, child)...)
		}
	case []any:
		for i, v := range n {
			found = append(found, findRefs(v, fmt.Sprintf("%s[%d]", path, i))...)
		}
	}
	return found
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
              query: SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] = 'loot.release_box' AND toInt64OrNull(SpanAttributes['box.release.latency_ms']) <= 5000
        total:
          metricSource:
            type: clickhouse
            spec:
              query: SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] = 'loot.release_box'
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

const v1alphaSLO = `apiVersion: openslo/v1alpha
kind: SLO
metadata:
  name: loot-delivery
spec:
  service: loot
  indicator:
    thresholdMetric:
      source: clickhouse
      queryType: query
      query: SELECT toInt64OrNull(SpanAttributes['box.release.latency_ms']) FROM otel_traces
  timeWindows:
    - unit: Day
      count: 28
      isRolling: true
  budgetingMethod: Occurrences
  objectives:
    - target: 0.99
      op: lte
      value: 5000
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
		{
			name: "Go and Markdown files are ignored",
			files: map[string]string{
				"README.md":   "not yaml: [",
				"slo_test.go": "package slo_test",
			},
		},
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
			name:    "empty document before an SLO",
			files:   map[string]string{"loot-delivery.yaml": "---\n---\n" + validSLO},
			wantErr: "loot-delivery.yaml: holds an empty YAML document",
		},
		{
			name: "label and annotation keys ending in Ref are allowed",
			files: map[string]string{"loot-delivery.yaml": strings.Replace(validSLO,
				"  name: loot-delivery\n",
				"  name: loot-delivery\n  labels:\n    gitRef: [main]\n  annotations:\n    gitRef: main\n", 1)},
		},
		{
			name: "label key ending in Ref inside an inline indicator is allowed",
			files: map[string]string{"loot-delivery.yaml": strings.Replace(validSLO,
				"      name: loot-delivery-ratio\n",
				"      name: loot-delivery-ratio\n      annotations:\n        sourceRef: clickhouse\n", 1)},
		},
		{
			name: "SLI query reads a field its event lacks",
			files: map[string]string{"loot-delivery.yaml": strings.Replace(validSLO,
				"SpanAttributes['box.release.latency_ms']", "SpanAttributes['box.item_count']", 1)},
			wantErr: "box.item_count is not a field of loot.release_box",
		},
		{
			name:    "older OpenSLO version",
			files:   map[string]string{"loot-delivery.yaml": v1alphaSLO},
			wantErr: "is openslo/v1alpha, want openslo/v1",
		},
		{
			name:    "alert policy by reference",
			files:   map[string]string{"loot-delivery.yaml": validSLO + "  alertPolicies:\n    - alertPolicyRef: page-oncall\n"},
			wantErr: "spec.alertPolicies[0].alertPolicyRef is not supported",
		},
		{
			name: "metric source by reference",
			files: map[string]string{"loot-delivery.yaml": strings.Replace(validSLO,
				"          metricSource:\n            type: clickhouse\n",
				"          metricSource:\n            metricSourceRef: events\n            type: clickhouse\n", 1)},
			wantErr: "spec.indicator.spec.ratioMetric.good.metricSource.metricSourceRef is not supported",
		},
		{
			name:    "duplicate key",
			files:   map[string]string{"loot-delivery.yaml": strings.Replace(validSLO, "    - target: 0.99\n", "    - target: 0.99\n      target: 0.95\n", 1)},
			wantErr: `key "target" already set in map`,
		},
		{
			name:    "json file",
			files:   map[string]string{"loot-delivery.json": "{}"},
			wantErr: "loot-delivery.json: not an OpenSLO file",
		},
		{
			name:    "file with no extension",
			files:   map[string]string{"loot-delivery": validSLO},
			wantErr: "loot-delivery: not an OpenSLO file",
		},
		{
			name: "dotfiles are ignored",
			files: map[string]string{
				".DS_Store":                     "\x00\x01",
				".loot-delivery.yaml.swp":       "\x00\x01",
				filepath.Join(".git", "config"): "[core]",
			},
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

// TestValidateDirSymlink is separate from the table because the table
// writes only regular files.
func TestValidateDirSymlink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "loot-delivery.yaml"), []byte(validSLO), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}

	err := validateDir(dir)

	const want = "linked: is a symlink, and slo/ holds only regular files"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("validateDir() = %v, want an error containing %q", err, want)
	}
}
