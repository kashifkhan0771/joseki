package joseki

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// go test -run TestErrorText -update writes the golden files again.
// Read the changes before you commit them.
var update = flag.Bool("update", false, "write the golden files in testdata/errors")

// withoutSnippet gives the text of an error without the lines that show the source.
func withoutSnippet(err error) string {
	var templateError *Error
	if !errors.As(err, &templateError) {
		return err.Error()
	}
	return strings.TrimSuffix(err.Error(), "\n"+templateError.Snippet)
}

// TestErrorText checks the full text of errors, with the snippet,
// against testdata/errors/<name>.golden.
func TestErrorText(t *testing.T) {
	long := strings.Repeat("<li>word</li>", 20)
	tests := []struct {
		name      string
		strict    bool
		templates map[string]string // "main" is rendered; with no "main", page.html is
	}{
		{"parse_error", false, map[string]string{"page.html": "<ul>\n  {% for x of items %}\n</ul>"}},
		{"render_error", false, map[string]string{"page.html": "one\n<p>{{ name | nope }}</p>\nthree"}},
		{"from_string_parse", false, map[string]string{"main": "Hi {{ name }"}},
		{"from_string_render", false, map[string]string{"main": "Hi {{ 1 / 0 }}"}},
		{"end_of_template", false, map[string]string{"main": "{% set x = 1 %}\n{{ (x"}},
		{"line_ten", false, map[string]string{"main": strings.Repeat("\n", 9) + "{{ 1 - 'a' }}"}},
		{"tabs_and_control_characters", false, map[string]string{"main": "\t\x1b[31m\t{{ 1 / 0 }}\r\nnext"}},
		{"wide_letters", false, map[string]string{"main": "héllo wörld {{ 1 / 0 }}"}},
		{"long_line_start", false, map[string]string{"main": "{{ 1 / 0 }}" + long}},
		{"long_line_middle", false, map[string]string{"main": long + "{{ 1 / 0 }}" + long}},
		{"long_line_end", false, map[string]string{"main": long + "{{ 1 / 0 }}"}},
		{"inside_include", false, map[string]string{
			"page.html": "{% include 'card.html' %}",
			"card.html": "<div>\n  {{ 1 / 0 }}\n</div>",
		}},
		{"parse_error_inside_include", false, map[string]string{
			"main":      "{% include 'card.html' %}",
			"card.html": "<div>\n  {{ }}\n</div>",
		}},
		{"missing_include", false, map[string]string{"page.html": "<div>\n  {% include 'nope.html' %}\n</div>"}},
		{"inside_parent_block", false, map[string]string{
			"page.html": "{% extends 'base.html' %}\n{% block a %}{{ super() }}{% endblock %}",
			"base.html": "<title>\n{% block a %}{{ 1 / 0 }}{% endblock %}",
		}},
		{"inside_macro", false, map[string]string{
			"main":       "{% from 'forms.html' import f %}\n{{ f(0) }}",
			"forms.html": "{% macro f(a) %}\n{{ 1 / a }}\n{% endmacro %}",
		}},
		{"strict_variable", true, map[string]string{"page.html": "Hi {{ nmae }}!"}},
		{"strict_attribute", true, map[string]string{"page.html": "Hi {{ user.nmae | upper }}!"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := New()
			env.SetLoader(MapLoader(test.templates))
			env.SetStrict(test.strict)

			var page *Template
			var err error
			if main, ok := test.templates["main"]; ok {
				page, err = env.FromString(main)
			} else {
				page, err = env.Get("page.html")
			}
			if err == nil {
				data := map[string]any{"name": "Ann", "user": user{Name: "Ann"}}
				_, err = page.RenderString(context.Background(), data)
			}
			var templateError *Error
			if !errors.As(err, &templateError) {
				t.Fatalf("got %v, want a *joseki.Error", err)
			}

			golden := filepath.Join("testdata", "errors", test.name+".golden")
			got := err.Error() + "\n"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("\n got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
