package wideevent_test

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"

	"github.com/ncolesummers/showrunner/internal/platform/telemetry/wideevent"
)

const journeysDir = "../../../../docs/journeys"

// journeyRow is one row of a journey's "Wide events" table.
type journeyRow struct {
	file      string
	event     string
	emitter   string
	fields    []attribute.Key
	sliFields []attribute.Key // bold in the table
}

var (
	codeSpan = regexp.MustCompile("`([^`]+)`")
	boldSpan = regexp.MustCompile("\\*\\*`([^`]+)`\\*\\*")
)

// parseJourney returns the rows of the table under "## Wide events".
func parseJourney(t *testing.T, path string) []journeyRow {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var rows []journeyRow
	inSection := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "## ") {
			inSection = line == "## Wide events"
			continue
		}
		if !inSection || !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 4 {
			t.Fatalf("%s: wide event row needs 4 cells, got %d: %s", path, len(cells), line)
		}
		event := codeSpan.FindStringSubmatch(cells[1])
		emitter := codeSpan.FindStringSubmatch(cells[2])
		if event == nil || emitter == nil {
			continue // the header and separator rows
		}
		row := journeyRow{file: filepath.Base(path), event: event[1], emitter: emitter[1]}
		for _, m := range codeSpan.FindAllStringSubmatch(cells[3], -1) {
			row.fields = append(row.fields, attribute.Key(m[1]))
		}
		for _, m := range boldSpan.FindAllStringSubmatch(cells[3], -1) {
			row.sliFields = append(row.sliFields, attribute.Key(m[1]))
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func journeyRows(t *testing.T) []journeyRow {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(journeysDir, "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []journeyRow
	for _, p := range paths {
		if filepath.Base(p) == "TEMPLATE.md" {
			continue
		}
		// A journey whose table is missing or mis-titled would otherwise
		// pass with nothing checked.
		found := parseJourney(t, p)
		if len(found) == 0 {
			t.Fatalf("%s has no rows under \"## Wide events\"", filepath.Base(p))
		}
		rows = append(rows, found...)
	}
	if len(rows) == 0 {
		t.Fatalf("no journeys found in %s", journeysDir)
	}
	return rows
}

// TestJourneyEventsAreInRegistry is the check issue #19 asks for: every wide
// event a journey names is in the registry, with the same fields.
func TestJourneyEventsAreInRegistry(t *testing.T) {
	t.Parallel()

	for _, row := range journeyRows(t) {
		t.Run(row.event, func(t *testing.T) {
			t.Parallel()

			def, ok := wideevent.Events[row.event]
			if !ok {
				t.Fatalf("%s names %s, which is not in telemetry/registry", row.file, row.event)
			}
			if prefix := row.emitter + "."; !strings.HasPrefix(row.event, prefix) {
				t.Errorf("%s: %s is emitted by %s, so its name must start with %q", row.file, row.event, row.emitter, prefix)
			}

			listed := map[attribute.Key]bool{}
			for _, k := range row.fields {
				listed[k] = true
				if _, ok := def.Fields[k]; !ok {
					t.Errorf("%s lists %s on %s, but the registry does not", row.file, k, row.event)
				}
			}
			for k := range def.Fields {
				// Domain fields are the project's own, outside the contract
				// namespace. Contract and upstream fields come from shared code.
				domain := wideevent.Defined[k] && !strings.HasPrefix(string(k), "showrunner.")
				if domain && !listed[k] {
					t.Errorf("the registry puts %s on %s, but %s does not list it", k, row.event, row.file)
				}
			}
			for _, k := range row.sliFields {
				if p := def.Fields[k].Presence; p != wideevent.Required && p != wideevent.Conditional {
					t.Errorf("%s feeds an SLI on %s, so it must be required or conditionally required", k, row.event)
				}
			}
		})
	}
}
