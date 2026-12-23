package joseki

import (
	"context"
	"strings"
	"testing"
)

func TestSetAutoescape(t *testing.T) {
	templates := MapLoader(map[string]string{
		"page.html": "{{ x }}", "page.XML": "{{ x }}", "page.txt": "{{ x }}", "page": "{{ x }}",
	})
	onlyText := func(name string) bool { return strings.HasSuffix(name, ".txt") }
	tests := []struct {
		name    string
		escapes func(string) bool // nil keeps the default
		escaped string            // the templates that should escape
	}{
		{"default", nil, "page.html page.XML"},
		{"by extension", EscapeByExtension, "page.html page.XML"},
		{"never", EscapeNever, ""},
		{"own function", onlyText, "page.txt"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := New()
			env.SetLoader(templates)
			if test.escapes != nil {
				env.SetAutoescape(test.escapes)
			}
			var escaped []string
			for _, name := range []string{"page.html", "page.XML", "page.txt", "page"} {
				if getAndRender(t, env, name, map[string]any{"x": "<"}) == "&lt;" {
					escaped = append(escaped, name)
				}
			}
			if got := strings.Join(escaped, " "); got != test.escaped {
				t.Errorf("escaped %q, want %q", got, test.escaped)
			}
		})
	}
}

func TestSafeStringFromGo(t *testing.T) {
	env := New()
	env.AddGlobal("icon", func(name string) SafeString { return SafeString("<i>" + name + "</i>") })
	// a function that asks for safe text must not get raw text marked as safe
	env.AddFilter("bold", func(text SafeString) SafeString { return "<b>" + text + "</b>" })

	data := map[string]any{"html": SafeString("<hr>"), "text": "<x>", "map": map[any]any{"k": "found"}}
	tests := []struct{ source, want string }{
		{"{{ html }}{{ icon('a') }}", "<hr><i>a</i>"},
		{"{{ text | bold }}{{ html | bold }}{{ nope | bold }}", "<b>&lt;x&gt;</b><b><hr></b><b></b>"},
		{"{{ map['k' | safe] }}", "found"},
		{"{{ html == '<hr>' }}{{ html is string }}{{ html | length }}", "truetrue4"},
	}
	for _, test := range tests {
		got, err := renderText(t, env, test.source, data)
		if err != nil || got != test.want {
			t.Errorf("%s\n got: %q, %v\nwant: %q", test.source, got, err, test.want)
		}
	}
}

// FuzzEscape makes sure no value can put raw HTML in the output.
func FuzzEscape(f *testing.F) {
	for _, seed := range []string{"<script>", `" onclick="x`, "'", "&lt;", "\x00<\xff", "a b"} {
		f.Add(seed)
	}
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"base.html": "{% block a %}{{ x }}{% endblock %}",
		"note.txt":  "{{ x }}{% macro m(a) %}{{ a }}{{ a ~ x }}{% endmacro %}",
	}))
	page, err := env.FromString(`{% extends "base.html" %}{% from "note.txt" import m %}{% block a %}
		{{ super() }}{{ x }}{{ [x, {"k": x}] }}{{ x ~ x }}{{ "" | safe ~ x }}{{ x + ("" | safe) }}
		{{ [x, "" | safe] | join(x) }}{{ x | list | join("" | safe) }}{{ x | e | upper }}{{ x | e | trim | string }}
		{{ x | title | truncate(5) }}{{ x | replace("a", "" | safe) }}{{ x | reverse }}{{ x | urlencode }}{{ x[:3] }}
		{{ m(x) ~ m(m(x)) }}{% include "note.txt" %}{% for c in x %}{{ c }}{% endfor %}
	{% endblock %}`)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, x string) {
		text, err := page.RenderString(context.Background(), map[string]any{"x": x})
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(text, `<>"'`) {
			t.Errorf("raw HTML in %q", text)
		}
	})
}
