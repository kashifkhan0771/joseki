package joseki

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type checkUser struct {
	Name    string
	Nick    string `joseki:"nickname"`
	Friends []*checkUser
	Extra   any
	private string //nolint:unused // the checker must say it is not there
}

func (u *checkUser) Greet(word string) string     { return word + " " + u.Name }
func (u *checkUser) Best() *checkUser             { return u }
func (u *checkUser) Try() (map[string]int, error) { return nil, nil }

type checkPage struct {
	Title  string
	User   *checkUser
	Users  []checkUser
	Scores map[string]int
	ByID   map[int]checkUser
	Pairs  [][]string
	Any    map[string]any
	Print  func(string) checkUser
	Made   time.Time
}

func TestCheck(t *testing.T) {
	templates := map[string]string{
		"base.html":    "{% set year = 1 %}{% block title %}{{ title }}{% endblock %}{% for u in users %}{% block row %}{% endblock %}{% endfor %}",
		"mid.html":     "{% extends 'base.html' %}{% block title %}{{ super() }}{% endblock %}",
		"badbase.html": "{% block title %}{{ titel }}{% endblock %}",
		"card.html":    "{{ card.name }}{{ title }}",
		"usercard":     "{{ user.nme }}",
		"globals":      "{{ site }}{{ title }}",
		"forms.html":   "{% macro button(label, kind='x') %}{{ label }}{{ site }}{% endmacro %}{% set size = 3 %}",
		"badforms":     "{% macro f() %}{{ title }}{% endmacro %}",
		"broken":       "a\n{% if %}",
		"loop":         "{% include 'loop' %}",
		"iloop":        "{% import 'iloop' as x %}",
		"eloop":        "{% extends 'eloop' %}",
		"shared":       "{% if subtitle is defined %}{{ subtitle.text }}{% else %}-{% endif %}",
	}
	tests := []struct {
		name   string
		source string
		want   []string // empty means no problems
	}{
		// names and attributes
		{"good names", "{{ title }}{{ user.name }}{{ user.nickname }}{{ User.Name }}{{ site }}", nil},
		{"unknown name", "{{ titel }}", []string{`line 1, column 4: "titel" is undefined`}},
		{"unknown field", "{{ user.nme }}", []string{`line 1, column 9: joseki.checkUser has no "nme"`}},
		{"private field", "{{ user.private }}", []string{`line 1, column 9: joseki.checkUser has no "private"`}},
		{"tagged field by Go name", "{{ user.nick }}", nil},
		{"unknown values are not checked", "{{ any.a.b.c }}{{ user.extra.x }}", nil},
		{"through a map", "{{ scores.ann.x }}", []string{`line 1, column 15: integer has no "x"`}},
		{"through an index", "{{ users[0].nme }}{{ by_id }}{{ ByID[4].nme }}", []string{
			`line 1, column 13: joseki.checkUser has no "nme"`,
			`line 1, column 22: "by_id" is undefined`,
			`line 1, column 41: joseki.checkUser has no "nme"`}},
		{"index by name", "{{ user['name'] }}{{ user['nme'] }}", []string{`line 1, column 26: joseki.checkUser has no "nme"`}},
		{"slice", "{{ users[1:][0].nme }}", []string{`line 1, column 17: joseki.checkUser has no "nme"`}},
		{"methods", "{{ user.greet('hi') }}{{ user.best.name }}{{ user.best().nme }}{{ user.try.a }}{{ made.year }}", []string{`line 1, column 58: joseki.checkUser has no "nme"`}},
		{"unknown method", "{{ user.gret('hi') }}", []string{`line 1, column 9: joseki.checkUser has no "gret"`}},
		{"function result", "{{ print('a').nme }}", []string{`line 1, column 15: joseki.checkUser has no "nme"`}},
		{"call something else", "{{ title() }}", []string{`line 1, column 9: can't call string, it is not a function`}},
		{"named argument for Go", "{{ user.greet(word='hi') }}", []string{`line 1, column 14: named arguments only work with macros, filters and tests`}},

		// filters and tests
		{"unknown filter", "{{ title | nope }}", []string{`line 1, column 12: unknown filter "nope"`}},
		{"unknown test", "{{ title is nope }}", []string{`line 1, column 13: unknown test "nope"`}},
		{"default allows missing", "{{ sub | default('x') }}{{ user.sub | d('x') }}", nil},
		{"default needs a real object", "{{ usr.sub | default('x') }}", []string{`line 1, column 4: "usr" is undefined`}},
		{"sorted list keeps its type", "{% for u in users | sort(attribute='name') | reverse %}{{ u.nme }}{% endfor %}", []string{`line 1, column 61: joseki.checkUser has no "nme"`}},
		{"first item", "{{ (users | first).nme }}", []string{`line 1, column 20: joseki.checkUser has no "nme"`}},

		// conditions on names that can't exist
		{"is defined", "{% if sub is defined %}{{ sub }}{% endif %}{{ sub if sub is defined else '' }}", nil},
		{"is defined and", "{% if sub is defined and sub.x %}{{ sub }}{% endif %}", nil},
		{"is undefined", "{% if sub is undefined or sub.x %}a{% else %}{{ sub }}{% endif %}", nil},
		{"not defined", "{% if not (user.sub is defined) %}a{% elif user.sub %}{{ user.sub }}{% endif %}", nil},
		{"defined name is still checked", "{% if title is defined %}{{ titel }}{% endif %}", []string{`line 1, column 29: "titel" is undefined`}},

		// loops
		{"loop", "{% for u in users %}{{ loop.index }}{{ u.name }}{{ u.nme }}{% endfor %}", []string{`line 1, column 54: joseki.checkUser has no "nme"`}},
		{"loop variable ends", "{% for u in users %}{% endfor %}{{ u }}", []string{`line 1, column 36: "u" is undefined`}},
		{"loop typo", "{% for u in users %}{{ loop.idx }}{{ loop.cycle('a') }}{% endfor %}", []string{`line 1, column 29: this loop has no "idx"`}},
		{"loop over a map", "{% for k, v in scores %}{{ k.x }}{{ v.x }}{% endfor %}", []string{`line 1, column 30: string has no "x"`, `line 1, column 39: integer has no "x"`}},
		{"loop over pairs", "{% for a, b in pairs %}{{ a.x }}{% endfor %}", []string{`line 1, column 29: string has no "x"`}},
		{"loop over a struct", "{% for x in user %}{% endfor %}", []string{`line 1, column 13: can't loop over joseki.checkUser`}},
		{"loop filter", "{% for u in users if u.nme %}{% endfor %}", []string{`line 1, column 24: joseki.checkUser has no "nme"`}},
		{"not pairs", "{% for a, b in users %}{% endfor %}", []string{`line 1, column 1: can't split joseki.checkUser into two names, need a pair`}},

		// set
		{"set", "{% set u = user %}{{ u.nme }}", []string{`line 1, column 24: joseki.checkUser has no "nme"`}},
		{"set to another type", "{% set u = user %}{% if title %}{% set u = 5 %}{% endif %}{{ u.nme }}", nil},
		{"set over data", "{% if title %}{% set user = 5 %}{% endif %}{{ user.name }}", nil},
		{"set in a loop ends", "{% for u in users %}{% set x = 1 %}{% endfor %}{{ x }}", []string{`line 1, column 51: "x" is undefined`}},

		// macros
		{"macro", "{% macro f(a, b=titel) %}{{ a.x }}{{ b }}{{ later }}{{ nme }}{% endmacro %}{% set later = 1 %}{{ f(1) }}", []string{
			`line 1, column 17: "titel" is undefined`, `line 1, column 56: "nme" is undefined`}},
		{"macro arguments", "{% macro f(a) %}{% endmacro %}{{ f(1, 2) }}{{ f(b=1) }}", []string{
			`line 1, column 35: macro f: takes at most 1 arguments, got 2`,
			`line 1, column 48: macro f: unknown argument "b"`}},

		// other templates
		{"include", "{% set card = user %}{% include 'card.html' %}{% include 'usercard' %}", []string{`usercard, line 1, column 9: joseki.checkUser has no "nme"`}},
		{"include not found", "{% include 'no' %}{% include ['no', 'no2'] %}{% include 'no' ignore missing %}{% include ['no', 'globals'] %}{% include title %}", []string{
			`line 1, column 1: template "no" not found`,
			`line 1, column 19: none of the templates in this list were found`}},
		{"include without context", "{% include 'globals' without context %}", []string{`globals, line 1, column 14: "title" is undefined`}},
		{"include loop", "{% include 'loop' %}", []string{`loop, line 1, column 1: include loop: loop includes loop`}},
		{"include a broken template", "{% include 'broken' %}", []string{`broken, line 2, column 7: expected a value but found "%}"`}},
		{"shared template", "{% include 'shared' %}", nil},
		{"import", "{% import 'forms.html' as f %}{{ f.button('a') }}{{ f.size }}{{ f.buton('a') }}{{ f.button(knd=1) }}", []string{
			`line 1, column 67: template "forms.html" has no "buton"`,
			`line 1, column 91: macro button: unknown argument "knd"`}},
		{"from import", "{% from 'forms.html' import button as b, nope %}{{ b(1, 2, 3) }}", []string{
			`line 1, column 42: template "forms.html" has no "nope" to import`,
			`line 1, column 53: macro button: takes at most 2 arguments, got 3`}},
		{"import sees no data", "{% import 'badforms' as f %}{% import 'badforms' as g %}", []string{`badforms, line 1, column 19: "title" is undefined`}},
		{"import loop", "{% import 'iloop' as f %}", []string{`iloop, line 1, column 1: import loop: iloop imports iloop`}},

		// inheritance
		{"extends", "{% extends 'mid.html' %}{% block title %}{{ super() }}{{ year }}{% endblock %}{% block row %}{{ u.nme }}{{ loop.index }}{% endblock %}", []string{`line 1, column 99: joseki.checkUser has no "nme"`}},
		{"block typo", "{% extends 'mid.html' %}{% block titel %}{% endblock %}", []string{`line 1, column 25: block "titel" is never shown, no parent template has it`}},
		{"block inside a block", "{% extends 'mid.html' %}{% block title %}{% block mine %}{{ x }}{% endblock %}{% endblock %}", []string{`line 1, column 61: "x" is undefined`}},
		{"parent block is replaced", "{% extends 'badbase.html' %}{% block title %}{% endblock %}", nil},
		{"parent block with super", "{% extends 'badbase.html' %}{% block title %}{{ super() }}{% endblock %}", []string{`badbase.html, line 1, column 21: "titel" is undefined`}},
		{"super without a parent", "{% block a %}{{ super() }}{% endblock %}", []string{`line 1, column 22: super() has nothing to show, no parent template has a block "a"`}},
		{"extends loop", "{% extends 'eloop' %}", []string{`eloop, line 1, column 1: extends loop: eloop extends eloop`}},
		{"parent not known", "{% extends title %}{% block a %}{{ maybe }}{{ user.nme }}{% endblock %}", []string{`line 1, column 52: joseki.checkUser has no "nme"`}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			env := New()
			env.AddGlobal("site", "x")
			env.SetLoader(MapLoader(templates))
			page, err := env.FromString(test.source)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, problem := range Check(page, reflect.TypeOf(&checkPage{})) {
				if problem.Snippet == "" {
					t.Errorf("no snippet in %v", problem)
				}
				got = append(got, withoutSnippet(problem))
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("\n got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

func TestCheckWithoutData(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{"forms": "{% macro f() %}{{ site }}{% endmacro %}"}))
	page, err := env.FromString("{% import 'forms' as f %}{{ f.f() }}{{ anything.at.all | nope }}")
	if err != nil {
		t.Fatal(err)
	}
	problems := Check(page, nil)
	if len(problems) != 1 || problems[0].Message != `unknown filter "nope"` {
		t.Errorf("got %v", problems)
	}
}

func TestCheckSandbox(t *testing.T) {
	env := New()
	env.SetSandbox(Sandbox{})
	page, err := env.FromString("{{ user.name }}{{ user.best }}{{ user.greet('a') }}")
	if err != nil {
		t.Fatal(err)
	}
	if problems := Check(page, reflect.TypeOf(checkPage{})); len(problems) != 2 {
		t.Errorf("got %v, want both methods reported", problems)
	}
}

func TestCheckReplacedFilter(t *testing.T) {
	env := New()
	env.AddFilter("first", func(any) any { return map[string]any{} })
	page, err := env.FromString("{{ (users | first).anything }}")
	if err != nil {
		t.Fatal(err)
	}
	if problems := Check(page, reflect.TypeOf(checkPage{})); len(problems) != 0 {
		t.Errorf("got %v", problems)
	}
}

// Templates made to be slow or deep must not hang or crash the checker.
func TestCheckHardTemplates(t *testing.T) {
	doubling := map[string]string{"t40": ""}
	for i := range 40 {
		doubling[fmt.Sprintf("t%d", i)] = strings.Repeat(fmt.Sprintf("{%% include 't%d' %%}", i+1), 2)
	}
	sources := map[string]string{
		"includes that double": "{% include 't0' %}",
		"long sum":             "{{ 1" + strings.Repeat("+1", 1_000_000) + " }}",
		"long and":             "{{ x is defined" + strings.Repeat(" and x", 100_000) + " }}",
		"nested defined":       "{{ " + strings.Repeat("(1 if ", 300) + "x" + strings.Repeat(" is defined else 2)", 300) + " }}",
	}
	for name, source := range sources {
		t.Run(name, func(t *testing.T) {
			env := New()
			env.SetLoader(MapLoader(doubling))
			page, err := env.FromString(source)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			Check(page, reflect.TypeOf(checkPage{}))
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}
}

// FuzzCheck makes sure no template can crash the checker.
func FuzzCheck(f *testing.F) {
	f.Add("{{ user.name }}{% for u in users | sort(attribute='name') %}{{ u.friends[0].name }}{% endfor %}")
	f.Add("{% macro f(a, b=1) %}{{ a }}{% endmacro %}{{ f(1) }}{% set x = user %}{{ x.best.nickname }}")
	f.Add("{% extends 'a' %}{% block b %}{{ super() }}{% endblock %}{% include 'a' %}{% from 'a' import c %}")
	f.Add("{% if a is defined and a.b %}{{ a }}{% elif not (c is undefined) %}{% endif %}")
	f.Fuzz(func(t *testing.T, source string) {
		env := New()
		env.SetLoader(MapLoader(map[string]string{"a": "{% block b %}{% endblock %}{% macro c() %}{% endmacro %}"}))
		page, err := env.FromString(source)
		if err != nil {
			return
		}
		Check(page, reflect.TypeOf(checkPage{}))
		Check(page, nil)
	})
}

// Everything the spec cases can render must pass the checker too, when it
// knows the filters but not the data.
func TestCheckAcceptsSpecCases(t *testing.T) {
	files, err := filepath.Glob("testdata/spec/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal("no spec files", err)
	}
	// these render fine, but have the kind of mistake Check looks for
	onPurpose := map[string]bool{
		"child block not in parent is not shown": true,
		"or stops early":                         true,
	}
	for _, file := range files {
		for _, test := range readSpecFile(t, file) {
			if test.Output == nil || onPurpose[test.Name] {
				continue
			}
			t.Run(test.Name, func(t *testing.T) {
				env := New()
				if test.Templates != nil {
					env.SetLoader(MapLoader(test.Templates))
				}
				page, err := env.FromString(test.Template)
				if err != nil {
					t.Fatal(err)
				}
				for _, problem := range Check(page, nil) {
					t.Errorf("%v", problem)
				}

				// With a type made from the data, a problem is only wrong when
				// strict mode, which stops at missing names, renders it fine.
				env.SetStrict(true)
				data := structFrom(test.Data)
				if page.Render(context.Background(), io.Discard, data) != nil {
					return
				}
				for _, problem := range Check(page, reflect.TypeOf(data)) {
					t.Errorf("with data: %v", problem)
				}
			})
		}
	}
}

// structFrom turns a map into a struct with the same names and values,
// so the checker knows which names there are.
func structFrom(data map[string]any) any {
	var fields []reflect.StructField
	var values []any
	for name, item := range data {
		if item == nil {
			continue
		}
		fields = append(fields, reflect.StructField{
			Name: fmt.Sprintf("Field%d", len(fields)),
			Type: reflect.TypeOf(item),
			Tag:  reflect.StructTag(fmt.Sprintf("joseki:%q", name)),
		})
		values = append(values, item)
	}
	result := reflect.New(reflect.StructOf(fields)).Elem()
	for i, item := range values {
		result.Field(i).Set(reflect.ValueOf(item))
	}
	return result.Interface()
}
