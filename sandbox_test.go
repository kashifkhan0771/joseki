package joseki

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// account has a method a template must not call, to check the sandbox.
type account struct {
	Name    string
	Friends []*account
	deleted bool
}

func (a *account) Delete() string          { a.deleted = true; return "deleted" }
func (a *account) Rename(to string) string { a.deleted = true; return to }

func TestSandboxStops(t *testing.T) {
	// each level includes the next one twice, so the work doubles every time
	doubling := map[string]string{"t30": ""}
	for i := range 30 {
		doubling[fmt.Sprintf("t%d", i)] = strings.Repeat(fmt.Sprintf("{%% include 't%d' %%}", i+1), 2)
	}
	nested := map[string]string{"n60": "", "self": "{% macro f() %}{% include 'self' %}{% endmacro %}{{ f() }}"}
	for i := range 60 {
		nested[fmt.Sprintf("n%d", i)] = fmt.Sprintf("{%% include 'n%d' %%}{%% import 'n%d' as x %%}", i+1, i+1)
		nested[fmt.Sprintf("i%d", i)] = fmt.Sprintf("{%% import 'i%d' as x %%}", i+1)
	}
	iterations := "more than 10000 loop rounds, macro calls and includes"
	tooBig := "text or list is more than 1048576 bytes"

	tests := []struct {
		name      string
		source    string
		templates map[string]string
		want      string // part of the message
	}{
		{"one long loop", "{% for x in big %}{% endfor %}", nil, iterations},
		{"nested loops", "{% for a in hundred %}{% for b in hundred %}{% for c in hundred %}{% endfor %}{% endfor %}{% endfor %}", nil, iterations},
		{"loop with a filter", "{% for x in big if false %}{% endfor %}", nil, iterations},
		{"loop over text", "{% for x in 'a' * 20000 %}{% endfor %}", nil, iterations},
		{"macros that double", "{% macro f(n) %}{% if n %}{{ f(n - 1) }}{{ f(n - 1) }}{% endif %}{% endmacro %}{{ f(40) }}", nil, iterations},
		{"includes that double", "{% include 't0' %}", doubling, iterations},

		{"macro without end", "{% macro f() %}{{ f() }}{% endmacro %}{{ f() }}", nil, "macro f: more than 50 macro calls inside each other"},
		{"deep includes", "{% include 'n0' %}", nested, "more than 50 includes inside each other"},
		{"deep imports", "{% import 'i0' as x %}", nested, "more than 50 imports inside each other"},

		{"big output", "{% for x in hundred %}{{ 'a' * 20000 }}{% endfor %}", nil, "output is more than 1048576 bytes"},
		{"big output from data", "{% for x in hundred %}{{ long }}{% endfor %}", nil, "output is more than 1048576 bytes"},
		{"big macro text", "{% macro f() %}{% for x in hundred %}{{ long }}{% endfor %}{% endmacro %}{% set x = f() %}", nil, "output is more than 1048576 bytes"},

		{"repeat", "{% set x = 'a' * 2000000000 %}", nil, tooBig},
		{"doubling text with ~", "{% set x = 'a' * 1000 %}" + strings.Repeat("{% set x = x ~ x %}", 40), nil, tooBig},
		{"doubling text with +", "{% set x = 'a' * 1000 %}" + strings.Repeat("{% set x = x + x %}", 40), nil, tooBig},
		{"doubling list with +", "{% set x = [1] %}" + strings.Repeat("{% set x = x + x %}", 40), nil, tooBig},
		{"list inside itself", "{% set x = [1] %}" + strings.Repeat("{% set x = [x, x] %}", 40) + "{{ x }}", nil, tooBig},
		{"map inside itself", "{% set x = {'a': 1} %}" + strings.Repeat("{% set x = {'a': x, 'b': x} %}", 40) + "{{ x }}", nil, tooBig},
		{"list many levels deep", "{% set x = [1] %}" + strings.Repeat("{% set x = [x] %}", 2000), nil, tooBig},
		{"list of big Go values", "{% set x = [article] %}" + strings.Repeat("{% set x = x + x %}", 15), nil, tooBig},
		{"replace", "{{ ('a' * 100000) | replace('', 'b' * 100000) }}", nil, tooBig},
		{"join", "{{ ('a' * 100000) | join('b' * 100000) }}", nil, tooBig},
		{"join safe text", "{{ ('a' * 100000) | join(('b' * 100000) | safe) }}", nil, tooBig},

		{"method", "{{ account.delete }}", nil, `method "Delete" can't be called in the sandbox`},
		{"method with brackets", "{{ account.delete() }}", nil, `method "delete" can't be called in the sandbox`},
		{"method with arguments", "{{ account.Rename('x') }}", nil, `method "Rename" can't be called in the sandbox`},
		{"method kept in a value", "{% set f = account.rename %}", nil, `method "Rename" can't be called in the sandbox`},
		{"method by key", "{{ account['Delete'] }}", nil, `method "Delete" can't be called in the sandbox`},
		{"method in join", "{{ [account] | join(attribute='delete') }}", nil, `method "Delete" can't be called in the sandbox`},
		{"method in sort", "{{ [account] | sort(attribute='delete') }}", nil, `method "Delete" can't be called in the sandbox`},
		{"method in a test", "{{ account.delete is defined }}", nil, `method "Delete" can't be called in the sandbox`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := New()
			env.SetLoader(MapLoader(test.templates))
			env.SetSandbox(Sandbox{})
			someone := &account{Name: "Ann"}
			data := map[string]any{
				"big":     make([]int, 1_000_000),
				"hundred": make([]int, 100),
				"long":    strings.Repeat("a", 20_000),
				"article": struct{ Body string }{strings.Repeat("a", 1000)},
				"account": someone,
			}

			started := time.Now()
			_, err := renderText(t, env, test.source, data)
			var templateError *Error
			if !errors.Is(err, ErrSandbox) || !errors.As(err, &templateError) {
				t.Fatalf("got %v, want a *joseki.Error that matches ErrSandbox", err)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("\n got: %v\nwant: %s", err, test.want)
			}
			if took := time.Since(started); took > 3*time.Second {
				t.Errorf("took %v to stop", took)
			}
			if someone.deleted {
				t.Error("the method was called")
			}
		})
	}
}

func TestSandboxAllows(t *testing.T) {
	ann := &account{Name: "Ann"}
	bob := &account{Name: "Bob", Friends: []*account{ann}}
	ann.Friends = []*account{bob} // a loop, which must not look like a huge value

	articles := make([]struct{ Title, Body string }, 1000)
	for i := range articles {
		articles[i].Title, articles[i].Body = fmt.Sprint(1000-i), strings.Repeat("a", 5000)
	}
	data := map[string]any{"ann": ann, "people": []*account{bob, ann}, "articles": articles, "hi": func() string { return "hi" }}

	tests := []struct{ name, source, want string }{
		{"fields", "{{ ann.name }}{{ ann.friends[0].name }}", "AnnBob"},
		{"values that point at each other", "{{ (people | sort(attribute='name') | first).name }}{{ ([ann] + people) | length }}", "Ann3"},
		{"sorting big data", "{{ (articles | sort(attribute='title') | first).title }}", "1"},
		{"functions from the data", "{{ hi() }}", "hi"},
		{"macros, loops and filters", "{% macro f(x) %}<{{ x }}>{% endmacro %}{% for x in [2, 1] | sort %}{{ f(x) }}{{ loop.cycle('a', 'b') }}{% endfor %}", "<1>a<2>b"},
		{"exactly the most output", "{% if ('a' * 1048000) | length %}{{ 'a' * 48 }}{% endif %}", strings.Repeat("a", 48)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := New()
			env.SetSandbox(Sandbox{})
			got, err := renderText(t, env, test.source, data)
			if err != nil || got != test.want {
				t.Errorf("got %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestSandboxSettings(t *testing.T) {
	env := New()
	env.SetSandbox(Sandbox{MaxLoopIterations: 3, MaxRecursionDepth: 2, MaxOutputBytes: 10, AllowMethods: true})
	data := map[string]any{"account": &account{}}
	macro := "{% macro f(n) %}{% if n > 1 %}{{ f(n - 1) }}{% endif %}{% endmacro %}"
	tests := []struct {
		source  string
		stopped bool
	}{
		{"{% for x in 'abc' %}{% endfor %}", false},
		{"{% for x in 'abcd' %}{% endfor %}", true},
		{macro + "{{ f(2) }}", false},
		{macro + "{{ f(3) }}", true},
		{"1234567890", false},
		{"12345678901", true},
		{"{{ account.delete }}", false},
	}
	for _, test := range tests {
		_, err := renderText(t, env, test.source, data)
		if stopped := errors.Is(err, ErrSandbox); stopped != test.stopped || (err != nil && !stopped) {
			t.Errorf("%s: got %v, want stopped = %v", test.source, err, test.stopped)
		}
	}
}

func TestSandboxTimeout(t *testing.T) {
	env := New()
	env.SetSandbox(Sandbox{MaxOutputBytes: 1 << 24})
	// no loops here, only a lot of work on big text
	source := "{% set x = 'a' * 10000000 %}" + strings.Repeat("{% set y = x ~ 'b' %}", 20_000)
	page, err := env.FromString(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	err = page.Render(ctx, discard{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want a deadline error", err)
	}
	if took := time.Since(started); took > 2*time.Second {
		t.Errorf("render took %v after the deadline", took)
	}
}

// TestDeepTemplates checks templates that go so deep that they would use up
// the stack. That would stop the whole test run, not only fail this test.
// It works without a sandbox too.
func TestDeepTemplates(t *testing.T) {
	// a quarter of what Go normally allows, so the limits have room to spare
	defer debug.SetMaxStack(debug.SetMaxStack(256 << 20))

	const parseLimit, renderLimit = "more than 1000 levels inside each other", "template goes too deep"
	many := 1_000_000
	ifs := func(count int, body string) string {
		return strings.Repeat("{% if 1 %}", count) + body + strings.Repeat("{% endif %}", count)
	}
	tests := []struct{ name, source, want string }{
		{"brackets", "{{ " + strings.Repeat("(", many), ""},
		{"closed brackets", "{{ " + strings.Repeat("(", many) + "1" + strings.Repeat(")", many) + " }}", parseLimit},
		{"lists", "{{ " + strings.Repeat("[", many) + strings.Repeat("]", many) + " }}", parseLimit},
		{"not", "{{ " + strings.Repeat("not ", many) + "1 }}", parseLimit},
		{"minus", "{{ " + strings.Repeat("- ", many) + "1 }}", parseLimit},
		{"else", "{{ " + strings.Repeat("1 if 0 else ", many) + "1 }}", parseLimit},
		{"if tags", ifs(many, ""), parseLimit},
		{"long sum", "{{ 1" + strings.Repeat(" + 1", many) + " }}", renderLimit},
		{"many filters", "{{ 1" + strings.Repeat(" | string", many) + " }}", renderLimit},
		{"many attributes", "{{ x" + strings.Repeat(".a", many) + " }}", renderLimit},
		{"macros with deep bodies", "{% macro f() %}" + ifs(900, "{{ f() }}") + "{% endmacro %}{{ f() }}", renderLimit},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := renderText(t, New(), test.source, nil)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("got %v, want %q", err, test.want)
			}
		})
	}

	// normal templates are far from the limits
	text, err := renderText(t, New(), ifs(900, "{{ 1"+strings.Repeat(" + 1", 5000)+" }}"), nil)
	if err != nil || text != "5001" {
		t.Errorf("got %q, %v, want 5001", text, err)
	}
}

// FuzzSandbox makes sure no template can panic or write more than allowed.
func FuzzSandbox(f *testing.F) {
	for _, seed := range []string{
		"{% set x = 'ab' * 9 %}{% set x = x ~ x %}{{ x }}", "{{ [l, l] | join('a' * 50) }}", "{{ s | replace('', s) }}",
		"{% macro g(n) %}{{ g(n) }}{% endmacro %}{{ g(1) }}", "{{ a.delete }}{{ a.Rename('x') }}", "{{ s | truncate(3, true, '', -9) }}",
		"{% for x in l %}{% for y in l if y %}{{ loop }}{% endfor %}{% endfor %}", "{{ l | sort(attribute='x') }}",
	} {
		f.Add(seed)
	}
	env := New()
	env.SetSandbox(Sandbox{MaxLoopIterations: 100, MaxRecursionDepth: 5, MaxOutputBytes: 1000})
	f.Fuzz(func(t *testing.T, source string) {
		page, err := env.FromString(source)
		if err != nil {
			return
		}
		someone := &account{Name: "Ann"}
		var out strings.Builder
		_ = page.Render(context.Background(), &out, map[string]any{"a": someone, "l": []any{3, "a", nil, 1.5}, "s": "héllo <b>"})
		if out.Len() > 1000 {
			t.Errorf("wrote %d bytes", out.Len())
		}
		if someone.deleted {
			t.Error("a method was called")
		}
	})
}
