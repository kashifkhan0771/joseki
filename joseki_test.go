package joseki

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type user struct {
	Name  string
	Admin bool
	Tags  []string
}

func (u user) Greet(word string) string { return word + ", " + u.Name }

// renderText is a small helper: parse the template, render it with data, return the text.
func renderText(t *testing.T, env *Env, source string, data any) (string, error) {
	t.Helper()
	page, err := env.FromString(source)
	if err != nil {
		return "", err
	}
	return page.RenderString(context.Background(), data)
}

func TestRender(t *testing.T) {
	data := map[string]any{
		"name":   "Ann",
		"user":   user{Name: "Bob", Admin: true, Tags: []string{"go", "rust", "zig"}},
		"items":  []int{3, 1, 2},
		"empty":  []string{},
		"prices": map[string]float64{"tea": 2.5, "cake": 4},
		"pairs":  [][]any{{"a", 1}, {"b", 2}},
		"none":   nil,
	}

	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"text and print", "Hi {{ name }}!", "Hi Ann!"},
		{"struct field", "{{ user.name }} {{ user.Name }}", "Bob Bob"},
		{"missing is empty", "[{{ nope }}][{{ nope.deeper[0] }}]", "[][]"},
		{"none is empty", "[{{ none }}]", "[]"},
		{"method call", `{{ user.greet("hi") }}`, "hi, Bob"},

		{"if", "{% if user.admin %}admin{% endif %}", "admin"},
		{"elif else", "{% if nope %}a{% elif empty %}b{% else %}c{% endif %}", "c"},
		{"for", "{% for x in items %}{{ x }}{% endfor %}", "312"},
		{"for else", "{% for x in empty %}x{% else %}none{% endfor %}", "none"},
		{"for over missing", "{% for x in nope %}x{% else %}none{% endfor %}", "none"},
		{"for map keys", "{% for key in prices %}{{ key }} {% endfor %}", "cake tea "},
		{"for map pairs", "{% for key, price in prices %}{{ key }}={{ price }} {% endfor %}", "cake=4.0 tea=2.5 "},
		{"for list pairs", "{% for letter, number in pairs %}{{ letter }}{{ number }}{% endfor %}", "a1b2"},
		{"for filter", "{% for x in items if x > 1 %}{{ x }}{{ loop.length }}{% endfor %}", "3222"},
		{"loop info", "{% for x in user.tags %}{{ loop.index }}{{ loop.index0 }}{{ loop.revindex }}{{ loop.first }}{{ loop.last }} {% endfor %}", "103truefalse 212falsefalse 321falsetrue "},
		{"loop cycle", "{% for x in items %}{{ loop.cycle('a', 'b') }}{% endfor %}", "aba"},
		{"loop prev next", "{% for x in items %}{{ loop.previtem }}-{{ loop.nextitem }} {% endfor %}", "-1 3-2 1- "},
		{"nested loops", "{% for a in [1, 2] %}{% for b in [1, 2] %}{{ a * b }}{% endfor %}{% endfor %}", "1224"},

		{"set", "{% set total = 1 + 2 %}{{ total }}", "3"},
		{"set in loop does not leak", "{% set x = 1 %}{% for i in items %}{% set x = 5 %}{% endfor %}{{ x }}", "1"},
		{"set wins over data", "{% set name = 'Cy' %}{{ name }}", "Cy"},

		{"integer math", "{{ 7 + 2 * 3 - 1 }} {{ 7 // 2 }} {{ -7 // 2 }} {{ -7 % 2 }} {{ 2 ** 10 }}", "12 3 -4 1 1024"},
		{"float math", "{{ 10 / 4 }} {{ 4 / 2 }} {{ 1.5 * 2 }} {{ 2 ** -1 }}", "2.5 2.0 3.0 0.5"},
		{"strings", `{{ "a" ~ 1 ~ none }} {{ "a" + "b" }} {{ "ab" * 2 }}`, "a1 ab abab"},
		{"lists", "{{ [1] + [2] }} {{ items[1:] }} {{ items[-1] }}", "[1 2] [1 2] 2"},
		{"compare", "{{ 1 < 2 }} {{ 1 == 1.0 }} {{ 'a' != 'b' }} {{ 1 < 2 < 3 }} {{ 3 > 2 > 2 }}", "true true true true false"},
		{"in", "{{ 'go' in user.tags }} {{ 'x' not in user.tags }} {{ 'nn' in name }} {{ 'tea' in prices }}", "true true true true"},
		{"and or", "{{ nope or 'guest' }} {{ name and 'yes' }} {{ not nope }}", "guest yes true"},
		{"inline if", "{{ 'big' if items|length > 2 else 'small' }}[{{ 'x' if nope }}]", "big[]"},

		{"filters", "{{ name | upper }} {{ items | sort | join(',') }} {{ price | default(9) }}", "ANN 1,2,3 9"},
		{"filter binds tight", "{{ 2 * 1.25 | round }}", "2.0"},
		{"tests", "{{ name is defined }} {{ nope is defined }} {{ 3 is odd }} {{ 4 is not odd }} {{ 9 is divisibleby(3) }}", "true false true true true"},
		{"list equality", "{{ [3, 1, 2] == items }} {{ [3] == items }}", "true false"},
		{"repeat below one", "[{{ 'ab' * 0 }}{{ 'ab' * -2 }}]", "[]"},
		{"map literal", "{% set m = {'a': 1, 'b': [2]} %}{{ m.a }}{{ m['b'][0] }}", "12"},
	}

	env := New()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := renderText(t, env, test.source, data)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != test.want {
				t.Errorf("\n got: %q\nwant: %q", got, test.want)
			}
		})
	}
}

func TestRenderErrors(t *testing.T) {
	data := map[string]any{"items": []int{1}, "user": user{Name: "Bob"}}
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"parse error", "{% if %}", `line 1, column 7: expected a value but found "%}"`},
		{"unknown filter", "\n  {{ 1 | nope }}", `line 2, column 10: unknown filter "nope"`},
		{"unknown test", "{{ 1 is nope }}", `line 1, column 9: unknown test "nope"`},
		{"filter error", "{{ 'a' | round }}", "line 1, column 10: filter round: round needs a number, got string"},
		{"divide by zero", "{{ 1 // 0 }}", "line 1, column 6: can't divide by zero"},
		{"bad math", "{{ 1 - 'a' }}", "line 1, column 6: can't use - on integer and string"},
		{"bad compare", "{{ 1 < 'a' }}", "line 1, column 6: can't compare integer and string"},
		{"call undefined", "{{ nope() }}", `line 1, column 8: "nope" is undefined, can't call it`},
		{"call not a function", "{{ items() }}", "line 1, column 9: can't call list, it is not a function"},
		{"wrong argument count", "{{ user.greet() }}", "line 1, column 14: function takes 1 arguments, got 0"},
		{"loop over number", "{% for x in 5 %}{% endfor %}", "line 1, column 13: can't loop over integer"},
		{"bad pair", "{% for a, b in items %}{% endfor %}", "line 1, column 1: can't split integer into two names, need a pair"},
		{"repeat too long", "{{ 'ab' * 9223372036854775807 }}", "line 1, column 9: repeated string would be too long"},
		{"map key not string", "{{ {1: 2} }}", "line 1, column 5: map keys must be strings, got integer"},
		{"error points deep inside", "{% for x in items %}{{ x + 'a' }}{% endfor %}", "line 1, column 26: can't use + on integer and string"},
	}

	env := New()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := renderText(t, env, test.source, data)
			if err == nil {
				t.Fatal("expected an error, got none")
			}
			var templateError *Error
			if !errors.As(err, &templateError) {
				t.Fatalf("expected *joseki.Error, got %T: %v", err, err)
			}
			if got := withoutSnippet(err); got != test.want {
				t.Errorf("\n got: %s\nwant: %s", got, test.want)
			}
		})
	}
}

func TestAddFilterTestAndGlobal(t *testing.T) {
	env := New()
	env.AddFilter("repeat", strings.Repeat)
	env.AddFilter("shout", func(text string) string { return strings.ToUpper(text) + "!" })
	env.AddTest("short", func(text string) bool { return len(text) < 4 })
	env.AddGlobal("site", map[string]any{"name": "Joseki"})
	env.AddGlobal("double", func(n int) int { return n * 2 })

	got, err := renderText(t, env, "{{ 'ab' | repeat(2) }} {{ 42 | shout }} {{ 'abc' is short }} {{ site.name }} {{ double(4) }} {{ name }}", map[string]any{"name": "data wins"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "abab 42! true Joseki 8 data wins"; got != want {
		t.Errorf("\n got: %q\nwant: %q", got, want)
	}

	// data wins over a global with the same name
	env.AddGlobal("name", "global")
	got, _ = renderText(t, env, "{{ name }}", map[string]any{"name": "data"})
	if got != "data" {
		t.Errorf("got %q, want data", got)
	}

	// a function of the wrong shape is a program mistake, so it panics
	defer func() {
		if recover() == nil {
			t.Error("AddFilter with a bad function should panic")
		}
	}()
	env.AddFilter("bad", "not a function")
}

func TestGoErrorsComeThrough(t *testing.T) {
	errNotAllowed := errors.New("not allowed")
	env := New()
	env.AddGlobal("check", func() (string, error) { return "", errNotAllowed })

	_, err := renderText(t, env, "{{ check() }}", nil)
	if !errors.Is(err, errNotAllowed) {
		t.Errorf("expected errors.Is to find the Go error, got %v", err)
	}
}

func TestStructData(t *testing.T) {
	got, err := renderText(t, New(), "{{ name }} {{ admin }}", user{Name: "Bob", Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Bob true" {
		t.Errorf("got %q", got)
	}
}

func TestContextStopsLoops(t *testing.T) {
	page, err := New().FromString("{% for x in items %}{% for y in items %}{% for z in items %}.{% endfor %}{% endfor %}{% endfor %}")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	started := time.Now()
	err = page.Render(ctx, discard{}, map[string]any{"items": make([]int, 2000)})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected a deadline error, got %v", err)
	}
	if took := time.Since(started); took > time.Second {
		t.Errorf("render took %v after the deadline", took)
	}
}

// discard is a writer that throws everything away.
type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func TestListKeyInAnyMap(t *testing.T) {
	// looking up a list in a map[any]any must not panic
	got, err := renderText(t, New(), "{{ [1] in data }}", map[string]any{"data": map[any]any{"a": 1}})
	if err != nil || got != "false" {
		t.Errorf("got %q, %v", got, err)
	}
}

// FuzzRender makes sure no template can make rendering panic.
func FuzzRender(f *testing.F) {
	seeds := []string{
		"{{ a.b[0] | upper }}", "{% for k, v in m %}{{ k }}{{ loop.cycle(1) }}{% endfor %}",
		"{{ 1 // 0 }}", "{{ 'a' * 3 ~ [1] + [2] }}", "{{ m[l] }}{{ l in m }}", "{{ s[1:-1] }}",
		"{{ f(1, 2) }}{{ s.nope() }}", "{{ 2 ** -2 }}{{ -(1 % -3) }}", "{{ l | sort | join | truncate(3) }}",
		"{{ x is divisibleby(0) }}", "{% set q = {'a': l} %}{{ q.a[0] }}",
		"{% macro g(a, b=a) %}{{ g(b) }}{% endmacro %}{{ g(1, b=2) }}",
		"{% import 'kit' as k %}{{ k.w('x') }}{% from 'kit' import w as v %}{{ v() }}",
		"{% extends 'base' %}{% block a %}{{ super() }}{% block b %}{% endblock %}{% endblock %}",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"base": "{% block a %}{% endblock %}{% block b %}{% block c %}{% endblock %}{% endblock %}",
		"kit":  "{% macro w(x) %}<{{ x }}>{% endmacro %}",
	}))
	data := map[string]any{
		"a": map[string]any{"b": []string{"x"}},
		"m": map[any]any{"k": 1, 2: "two"},
		"l": []any{3, "a", nil, 1.5},
		"s": "héllo",
		"f": func(a, b int) int { return a + b },
	}
	f.Fuzz(func(t *testing.T, source string) {
		page, err := env.FromString(source)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = page.Render(ctx, discard{}, data)
	})
}

func TestRenderFromManyGoroutines(t *testing.T) {
	page, err := New().FromString("{% for x in items %}{% set y = x * 2 %}{{ y }}{% endfor %}")
	if err != nil {
		t.Fatal(err)
	}

	// render the same template from many goroutines at once;
	// run with -race to catch shared state
	results := make(chan string, 20)
	for i := range 20 {
		go func() {
			text, _ := page.RenderString(context.Background(), map[string]any{"items": []int{i, i}})
			results <- text
		}()
	}
	seen := map[string]bool{}
	for range 20 {
		seen[<-results] = true
	}
	if len(seen) != 20 {
		t.Errorf("expected 20 different results, got %d", len(seen))
	}
}
