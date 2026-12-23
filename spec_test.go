package joseki

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// specCase is one test case from a file in testdata/spec.
// A case gives either the expected output or the expected error, not both.
// Templates holds other templates by name, for tags like {% include %}.
// Escape runs the case with the default escaping. Without it escaping is off,
// so cases about other things can print any text.
// Strict runs the case in strict mode.
// Error is the message without the snippet. errors_test.go checks those.
type specCase struct {
	Name      string            `json:"name"`
	Template  string            `json:"template"`
	Templates map[string]string `json:"templates"`
	Data      map[string]any    `json:"data"`
	Escape    bool              `json:"escape"`
	Strict    bool              `json:"strict"`
	Output    *string           `json:"output"` // a pointer, so "" can be the expected output
	Error     string            `json:"error"`
}

// TestSpec runs every case in testdata/spec/*.json.
// Each file holds a list of cases, grouped by topic.
func TestSpec(t *testing.T) {
	files, err := filepath.Glob("testdata/spec/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no spec files found in testdata/spec")
	}

	for _, file := range files {
		topic := strings.TrimSuffix(filepath.Base(file), ".json")
		for _, test := range readSpecFile(t, file) {
			t.Run(topic+"/"+test.Name, func(t *testing.T) {
				runSpecCase(t, test)
			})
		}
	}
}

func runSpecCase(t *testing.T, test specCase) {
	env := New()
	if test.Templates != nil {
		env.SetLoader(MapLoader(test.Templates))
	}
	env.SetStrict(test.Strict)
	if !test.Escape {
		env.SetAutoescape(EscapeNever)
	}

	page, err := env.FromString(test.Template)
	if err == nil {
		var output string
		output, err = page.RenderString(context.Background(), test.Data)
		if err == nil && test.Output != nil {
			if output != *test.Output {
				t.Errorf("\n got: %q\nwant: %q", output, *test.Output)
			}
			return
		}
	}

	switch {
	case test.Output != nil:
		t.Errorf("unexpected error: %v", err)
	case err == nil:
		t.Errorf("expected error %q, got none", test.Error)
	case withoutSnippet(err) != test.Error:
		t.Errorf("\n got error: %s\nwant error: %s", withoutSnippet(err), test.Error)
	}
}

// readSpecFile reads and checks one spec file.
func readSpecFile(t *testing.T, file string) []specCase {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	// read numbers exactly, and fail on unknown fields so a typo
	// in a case is caught instead of being quietly ignored
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var cases []specCase
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("%s: %v", file, err)
	}

	seen := map[string]bool{}
	for i, test := range cases {
		if test.Name == "" || seen[test.Name] {
			t.Fatalf("%s: case %d needs a unique name, got %q", file, i, test.Name)
		}
		seen[test.Name] = true
		if (test.Output == nil) == (test.Error == "") {
			t.Fatalf("%s: case %q needs exactly one of output or error", file, test.Name)
		}
		cases[i].Data, _ = fixNumbers(test.Data).(map[string]any)
	}
	return cases
}

// fixNumbers turns JSON numbers into int64 when whole, or float64 otherwise,
// the same types the template language uses for 1 and 1.5.
func fixNumbers(data any) any {
	switch data := data.(type) {
	case json.Number:
		if whole, err := data.Int64(); err == nil {
			return whole
		}
		number, _ := data.Float64()
		return number
	case map[string]any:
		for key, item := range data {
			data[key] = fixNumbers(item)
		}
	case []any:
		for i, item := range data {
			data[i] = fixNumbers(item)
		}
	}
	return data
}
