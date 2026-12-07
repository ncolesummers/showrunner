package wideevent_test

import (
	"slices"
	"strings"
	"testing"
)

func TestParseJourney(t *testing.T) {
	t.Parallel()

	const header = "## Wide events\n\n| Step | Event | Emitted by | Fields |\n|---|---|---|---|\n"

	tests := []struct {
		name       string
		doc        string
		wantEvents []string
		wantErr    string
	}{
		{
			name:       "a row with fields and an SLI field",
			doc:        header + "| 1 | `loot.open_box` | `loot` | `box.id`, **`box.tier`** |\n",
			wantEvents: []string{"loot.open_box"},
		},
		{
			name:       "trailing whitespace after the last pipe",
			doc:        header + "| 1 | `loot.open_box` | `loot` | `box.id` |  \n",
			wantEvents: []string{"loot.open_box"},
		},
		{
			name:       "rows outside the section are ignored",
			doc:        "## Steps\n\n| a | b |\n\n" + header + "| 1 | `loot.open_box` | `loot` | `box.id` |\n\n## SLI\n\n| x | y |\n",
			wantEvents: []string{"loot.open_box"},
		},
		{
			name:    "an event without backticks",
			doc:     header + "| 1 | loot.open_box | `loot` | `box.id` |\n",
			wantErr: "needs an event and an emitter in backticks",
		},
		{
			name:    "an emitter without backticks",
			doc:     header + "| 1 | `loot.open_box` | loot | `box.id` |\n",
			wantErr: "needs an event and an emitter in backticks",
		},
		{
			name:    "a row with too few cells",
			doc:     header + "| 1 | `loot.open_box` | `loot` |\n",
			wantErr: "needs 4 cells",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rows, err := parseJourney(strings.NewReader(tt.doc), "j.md")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var events []string
			for _, r := range rows {
				events = append(events, r.event)
			}
			if !slices.Equal(events, tt.wantEvents) {
				t.Fatalf("events = %v, want %v", events, tt.wantEvents)
			}
		})
	}
}

func TestParseJourneyFields(t *testing.T) {
	t.Parallel()

	doc := "## Wide events\n\n| Step | Event | Emitted by | Fields |\n|---|---|---|---|\n" +
		"| 1 | `loot.open_box` | `loot` | `crawler.id`, **`box.id`** |\n"
	rows, err := parseJourney(strings.NewReader(doc), "j.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.emitter != "loot" {
		t.Errorf("emitter = %q, want loot", r.emitter)
	}
	if got := len(r.fields); got != 2 {
		t.Errorf("got %d fields, want 2: %v", got, r.fields)
	}
	if len(r.sliFields) != 1 || r.sliFields[0] != "box.id" {
		t.Errorf("sliFields = %v, want [box.id]", r.sliFields)
	}
}
