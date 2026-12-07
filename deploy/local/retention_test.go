// Package local_test checks the local stack that make up starts. See ADR 7.
//
// This file holds the parts that need no stack, so make test runs them.
package local_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"go.yaml.in/yaml/v2"
)

// sloWindow parses an OpenSLO duration such as 28d. It rejects the calendar
// units M, Q, and Y on purpose: they have no fixed length to compare a
// retention with.
func sloWindow(s string) (time.Duration, error) {
	units := map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}
	if len(s) < 2 {
		return 0, fmt.Errorf("duration %q: too short", s)
	}
	unit, ok := units[s[len(s)-1]]
	if !ok {
		return 0, fmt.Errorf("duration %q: want the unit m, h, d, or w. The calendar units M, Q, and Y have no fixed length, so retention cannot be checked against them", s)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("duration %q: want a positive whole number before the unit", s)
	}
	return time.Duration(n) * unit, nil
}

// longestSLOWindow returns the longest timeWindow of the SLOs in dir.
func longestSLOWindow(dir string) (time.Duration, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return 0, err
	}
	if len(paths) == 0 {
		return 0, fmt.Errorf("no SLO files in %s", dir)
	}
	var longest time.Duration
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		var slo struct {
			Spec struct {
				TimeWindow []struct {
					Duration string `yaml:"duration"`
				} `yaml:"timeWindow"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(content, &slo); err != nil {
			return 0, fmt.Errorf("%s: %w", path, err)
		}
		if len(slo.Spec.TimeWindow) == 0 {
			return 0, fmt.Errorf("%s: no timeWindow", path)
		}
		for _, w := range slo.Spec.TimeWindow {
			d, err := sloWindow(w.Duration)
			if err != nil {
				return 0, fmt.Errorf("%s: %w", path, err)
			}
			longest = max(longest, d)
		}
	}
	return longest, nil
}

var ttlPattern = regexp.MustCompile(`TTL toDateTime\(Timestamp\) \+ toInterval(Day|Hour)\((\d+)\)`)

// tableTTL reads the retention out of a table's engine_full.
func tableTTL(engine string) (time.Duration, error) {
	m := ttlPattern.FindStringSubmatch(engine)
	if m == nil {
		return 0, fmt.Errorf("no TTL on Timestamp in days or hours in %q", engine)
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return 0, err
	}
	if m[1] == "Day" {
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.Duration(n) * time.Hour, nil
}

func TestTableTTL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		engine  string
		want    time.Duration
		wantErr bool
	}{
		{name: "days", engine: "MergeTree PARTITION BY toDate(Timestamp) TTL toDateTime(Timestamp) + toIntervalDay(35) SETTINGS x = 1", want: 35 * 24 * time.Hour},
		{name: "hours", engine: "MergeTree TTL toDateTime(Timestamp) + toIntervalHour(36)", want: 36 * time.Hour},
		{name: "no ttl", engine: "MergeTree ORDER BY (ServiceName)", wantErr: true},
		{name: "ttl on another column", engine: "MergeTree TTL toDateTime(Start) + toIntervalDay(35)", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tableTTL(tt.engine)
			if (err != nil) != tt.wantErr {
				t.Fatalf("tableTTL() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("tableTTL() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSLOWindow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{in: "28d", want: 28 * 24 * time.Hour},
		{in: "4w", want: 28 * 24 * time.Hour},
		{in: "90m", want: 90 * time.Minute},
		{in: "1M", wantErr: true},
		{in: "d", wantErr: true},
		{in: "-3d", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got, err := sloWindow(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("sloWindow(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("sloWindow(%q) = %s, want %s", tt.in, got, tt.want)
			}
		})
	}
}

func TestLongestSLOWindow(t *testing.T) {
	t.Parallel()
	slo := func(durations ...string) string {
		out := "spec:\n  timeWindow:\n"
		for _, d := range durations {
			out += "    - duration: " + d + "\n      isRolling: true\n"
		}
		return out
	}
	tests := []struct {
		name    string
		files   map[string]string
		want    time.Duration
		wantErr bool
	}{
		{name: "longest across files", files: map[string]string{"a.yaml": slo("7d"), "b.yaml": slo("28d"), "c.yaml": slo("1h")}, want: 28 * 24 * time.Hour},
		{name: "longest within a file", files: map[string]string{"a.yaml": slo("1d", "2w")}, want: 14 * 24 * time.Hour},
		{name: "no files", files: map[string]string{}, wantErr: true},
		{name: "no time window", files: map[string]string{"a.yaml": "spec: {}\n"}, wantErr: true},
		{name: "calendar unit", files: map[string]string{"a.yaml": slo("1M")}, wantErr: true},
		{name: "not yaml", files: map[string]string{"a.yaml": "spec: [\n"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}
			got, err := longestSLOWindow(dir)
			if (err != nil) != tt.wantErr {
				t.Fatalf("longestSLOWindow() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("longestSLOWindow() = %s, want %s", got, tt.want)
			}
		})
	}
}

// TestRepoSLOWindows checks that the SLO files in the repo have windows this
// package can read, so the retention test cannot fail on its own parsing.
func TestRepoSLOWindows(t *testing.T) {
	t.Parallel()
	got, err := longestSLOWindow(filepath.Join("..", "..", "slo"))
	if err != nil {
		t.Fatalf("longestSLOWindow() error = %v", err)
	}
	if got <= 0 {
		t.Errorf("longestSLOWindow() = %s, want a positive duration", got)
	}
}
