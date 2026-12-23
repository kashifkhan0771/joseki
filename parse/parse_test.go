package parse

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kashifkhan0771/joseki/tree"
)

// showNodes writes the tree as short text, so test cases stay easy to read.
// Nodes are split by spaces. Expressions put (brackets) around every
// operator, so you can see exactly how things were grouped.
func showNodes(nodes []tree.Node) string {
	var parts []string
	for _, node := range nodes {
		parts = append(parts, showNode(node))
	}
	return strings.Join(parts, " ")
}

// showTemplate writes a whole template: the extends tag if any, then the body.
func showTemplate(template *tree.Template) string {
	text := showNodes(template.Body)
	if template.Extends != nil {
		text = strings.TrimSpace("(extends " + show(template.Extends.Name) + ") " + text)
	}
	return text
}

func showNode(node tree.Node) string {
	switch node := node.(type) {
	case *tree.Macro:
		var parameters []string
		for _, parameter := range node.Parameters {
			text := parameter.Name
			if parameter.Default != nil {
				text += "=" + show(parameter.Default)
			}
			parameters = append(parameters, text)
		}
		return "(macro " + node.Name + "(" + strings.Join(parameters, ", ") + ") [" + showNodes(node.Body) + "])"
	case *tree.Import:
		return "(import " + show(node.Template) + " as " + node.Name + ")"
	case *tree.FromImport:
		var names []string
		for _, imported := range node.Names {
			names = append(names, imported.Name+" as "+imported.Alias)
		}
		return "(from " + show(node.Template) + " import " + strings.Join(names, ", ") + ")"
	case *tree.Autoescape:
		return fmt.Sprintf("(autoescape %t [%s])", node.On, showNodes(node.Body))
	case *tree.Block:
		return "(block " + node.Name + " [" + showNodes(node.Body) + "])"
	case *tree.Text:
		return fmt.Sprintf("%q", node.Value)
	case *tree.Print:
		return "{{" + show(node.Value) + "}}"
	case *tree.Set:
		return "(set " + node.Name + " = " + show(node.Value) + ")"
	case *tree.Include:
		text := "(include " + show(node.Name)
		if node.IgnoreMissing {
			text += " ignore missing"
		}
		if node.WithoutContext {
			text += " without context"
		}
		return text + ")"
	case *tree.If:
		text := "(if"
		for i, branch := range node.Branches {
			if i > 0 {
				text += " elif"
			}
			text += " " + show(branch.Condition) + " [" + showNodes(branch.Body) + "]"
		}
		if node.Else != nil {
			text += " else [" + showNodes(node.Else) + "]"
		}
		return text + ")"
	case *tree.For:
		text := "(for " + strings.Join(node.Names, ",") + " in " + show(node.Items)
		if node.Filter != nil {
			text += " if " + show(node.Filter)
		}
		text += " [" + showNodes(node.Body) + "]"
		if node.Else != nil {
			text += " else [" + showNodes(node.Else) + "]"
		}
		return text + ")"
	}
	return fmt.Sprintf("unknown node %T", node)
}

func show(expression tree.Expression) string {
	switch e := expression.(type) {
	case nil:
		return ""
	case *tree.Literal:
		if text, isString := e.Value.(string); isString {
			return fmt.Sprintf("%q", text)
		}
		if e.Value == nil {
			return "none"
		}
		return fmt.Sprint(e.Value)
	case *tree.Variable:
		return e.Name
	case *tree.List:
		var items []string
		for _, item := range e.Items {
			items = append(items, show(item))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *tree.Map:
		var entries []string
		for _, entry := range e.Entries {
			entries = append(entries, show(entry.Key)+": "+show(entry.Value))
		}
		return "{" + strings.Join(entries, ", ") + "}"
	case *tree.Attribute:
		return show(e.Object) + "." + e.Name
	case *tree.Index:
		return show(e.Object) + "[" + show(e.Key) + "]"
	case *tree.Slice:
		return show(e.Object) + "[" + show(e.Start) + ":" + show(e.Stop) + "]"
	case *tree.Call:
		return show(e.Function) + "(" + showArguments(e.Arguments) + ")"
	case *tree.Filter:
		return "(" + show(e.Value) + " | " + e.Name + showOptionalArguments(e.Arguments) + ")"
	case *tree.Test:
		is := " is "
		if e.Not {
			is = " is not "
		}
		return "(" + show(e.Value) + is + e.Name + showOptionalArguments(e.Arguments) + ")"
	case *tree.Unary:
		return "(" + e.Operator + " " + show(e.Value) + ")"
	case *tree.Binary:
		return "(" + show(e.Left) + " " + e.Operator + " " + show(e.Right) + ")"
	case *tree.InlineIf:
		return "(" + show(e.Then) + " if " + show(e.Condition) + " else " + show(e.Else) + ")"
	}
	return fmt.Sprintf("unknown expression %T", expression)
}

// showArguments writes a, b, name=c.
func showArguments(arguments tree.Arguments) string {
	var parts []string
	for _, value := range arguments.Positional {
		parts = append(parts, show(value))
	}
	for _, named := range arguments.Named {
		parts = append(parts, named.Name+"="+show(named.Value))
	}
	return strings.Join(parts, ", ")
}

// showOptionalArguments writes (a, b) for filters and tests,
// or nothing when there are no arguments.
func showOptionalArguments(arguments tree.Arguments) string {
	if arguments.Positional == nil && arguments.Named == nil {
		return ""
	}
	return "(" + showArguments(arguments) + ")"
}

func TestTemplate(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		// body parts
		{"text", "hello", `"hello"`},
		{"print", "Hi {{ name }}!", `"Hi " {{name}} "!"`},
		{"set", "{% set total = 0 %}", "(set total = 0)"},
		{"include", `{% include "a.html" %}`, `(include "a.html")`},
		{"include expression", `{% include page ~ ".html" %}`, `(include (page ~ ".html"))`},
		{"include list", `{% include ["a", "b"] %}`, `(include ["a", "b"])`},
		{"include with context", `{% include "a" with context %}`, `(include "a")`},
		{"include all options", `{% include "a" ignore missing without context %}`, `(include "a" ignore missing without context)`},
		{"if", "{% if a %}x{% endif %}", `(if a ["x"])`},
		{"if elif else", "{% if a %}x{% elif b %}y{% elif c %}{% else %}z{% endif %}", `(if a ["x"] elif b ["y"] elif c [] else ["z"])`},
		{"for", "{% for item in items %}{{ item }}{% endfor %}", "(for item in items [{{item}}])"},
		{"for two names", "{% for key, value in map %}{% endfor %}", "(for key,value in map [])"},
		{"for else", "{% for x in xs %}a{% else %}b{% endfor %}", `(for x in xs ["a"] else ["b"])`},
		{"for filter", "{% for x in xs if x.ok %}{% endfor %}", "(for x in xs if x.ok [])"},
		{"nested", "{% for x in xs %}{% if x %}{{ x }}{% endif %}{% endfor %}", "(for x in xs [(if x [{{x}}])])"},
		{"block", "{% block a %}x{% endblock %}", `(block a ["x"])`},
		{"block with end name", "{% block a %}{% block b %}{% endblock b %}{% endblock a %}", "(block a [(block b [])])"},
		{"autoescape", "{% autoescape true %}a{% autoescape False %}{% endautoescape %}{% endautoescape %}", `(autoescape true ["a" (autoescape false [])])`},
		{"extends", `{% extends "a.html" %}{% set x = 1 %}`, `(extends "a.html") (set x = 1)`},
		{"extends after blank text", "\n{# note #}\n{% extends page ~ '.html' %}", `(extends (page ~ ".html"))`},
		{"macro", "{% macro f(a, b=1 + 2) %}{{ a }}{% endmacro %}", "(macro f(a, b=(1 + 2)) [{{a}}])"},
		{"macro with end name", "{% macro f() %}{% endmacro f %}", "(macro f() [])"},
		{"block after a macro", "{% macro f() %}{% endmacro %}{% block a %}{% endblock %}", "(macro f() []) (block a [])"},
		{"import", `{% import "a" ~ x as forms %}`, `(import ("a" ~ x) as forms)`},
		{"from import", `{% from "a" import b, c as d %}`, `(from "a" import b as b, c as d)`},

		// values
		{"literals", "{{ [1, 2.5, 'a', true, False, none, None] }}", `{{[1, 2.5, "a", true, false, none, none]}}`},
		{"map", `{{ {"a": 1, b: [2],} }}`, `{{{"a": 1, b: [2]}}}`},
		{"empty list and map", "{{ [] }}{{ {} }}", "{{[]}} {{{}}}"},
		{"trailing comma", "{{ [1, 2,] }}", "{{[1, 2]}}"},
		{"grouping", "{{ (a + b) * c }}", "{{((a + b) * c)}}"},

		// after a value
		{"attribute", "{{ user.name.first }}", "{{user.name.first}}"},
		{"dot index", "{{ items.0.name }}", "{{items[0].name}}"},
		{"index", `{{ a[0]["b"] }}`, `{{a[0]["b"]}}`},
		{"slices", "{{ a[1:3] }}{{ a[:3] }}{{ a[1:] }}{{ a[:] }}", "{{a[1:3]}} {{a[:3]}} {{a[1:]}} {{a[:]}}"},
		{"call", "{{ f() }}{{ g(1, x, size=2) }}", "{{f()}} {{g(1, x, size=2)}}"},
		{"method call", "{{ user.greet('hi') }}", `{{user.greet("hi")}}`},

		// operator order, weakest to strongest
		{"or and not", "{{ not a or b and c }}", "{{((not a) or (b and c))}}"},
		{"compare", "{{ a + 1 == b }}", "{{((a + 1) == b)}}"},
		{"in and not in", "{{ a in b }}{{ a not in b }}", "{{(a in b)}} {{(a not in b)}}"},
		{"not in vs not", "{{ not a in b }}", "{{(not (a in b))}}"},
		{"compare chain", "{{ a < b < c }}", "{{((a < b) and (b < c))}}"},
		{"add vs multiply", "{{ a + b * c - d }}", "{{((a + (b * c)) - d)}}"},
		{"join between add and multiply", "{{ a ~ b * c }}{{ a + b ~ c }}", "{{(a ~ (b * c))}} {{(a + (b ~ c))}}"},
		{"divide", "{{ a / b // c % d }}", "{{(((a / b) // c) % d)}}"},
		{"power", "{{ a * b ** c }}", "{{(a * (b ** c))}}"},
		{"sign", "{{ -a + -b }}{{ --a }}", "{{((- a) + (- b))}} {{(- (- a))}}"},
		{"inline if", "{{ a if b else c }}{{ a if b }}", "{{(a if b else c)}} {{(a if b else )}}"},
		{"inline if chain", "{{ a if b else c if d else e }}", "{{(a if b else (c if d else e))}}"},

		// filters and tests
		{"filter", "{{ name | upper }}", "{{(name | upper)}}"},
		{"filter args", "{{ x | round(2) | default('-', true) }}", `{{((x | round(2)) | default("-", true))}}`},
		{"filter binds tight", "{{ price * qty | round(2) }}", "{{(price * (qty | round(2)))}}"},
		{"filter after sign", "{{ -x | abs }}", "{{((- x) | abs)}}"},
		{"filter after attribute", "{{ user.name | upper }}", "{{(user.name | upper)}}"},
		{"test", "{{ x is defined }}{{ x is not none }}", "{{(x is defined)}} {{(x is not none)}}"},
		{"test args", "{{ x is divisibleby(3) }}", "{{(x is divisibleby(3))}}"},
		{"not test", "{{ not x is even }}", "{{(not (x is even))}}"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			template, err := Template(test.source)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := showTemplate(template); got != test.want {
				t.Errorf("\n got: %s\nwant: %s", got, test.want)
			}
		})
	}
}

func TestTemplatePositions(t *testing.T) {
	template, err := Template("ab\n{% if x %}{{ a + b }}{% endif %}")
	if err != nil {
		t.Fatal(err)
	}

	nodes := template.Body
	ifNode := nodes[1].(*tree.If)
	print := ifNode.Branches[0].Body[0].(*tree.Print)
	plus := print.Value.(*tree.Binary)

	// each part points at where it starts; an operator points at itself
	checks := []struct {
		name string
		got  tree.Position
		want tree.Position
	}{
		{"text", nodes[0].Where(), tree.Position{Line: 1, Column: 1}},
		{"if", ifNode.Where(), tree.Position{Line: 2, Column: 1}},
		{"print", print.Where(), tree.Position{Line: 2, Column: 11}},
		{"plus", plus.Where(), tree.Position{Line: 2, Column: 16}},
		{"b", plus.Right.Where(), tree.Position{Line: 2, Column: 18}},
	}
	for _, check := range checks {
		if check.got != check.want {
			t.Errorf("%s: got %+v, want %+v", check.name, check.got, check.want)
		}
	}
}

func TestTemplateErrors(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"splitter error comes through", "{{ x", "line 1, column 1: tag is not closed, missing }}"},
		{"empty print", "{{ }}", `line 1, column 4: expected a value but found "}}"`},
		{"missing print end", "{{ a b }}", `line 1, column 6: expected "}}" but found "b"`},
		{"if not closed", "a\n{% if x %}b", "line 2, column 1: {% if %} is not closed, missing {% endif %}"},
		{"for not closed", "{% for x in y %}{% else %}", "line 1, column 1: {% for %} is not closed, missing {% endfor %}"},
		{"lonely endif", "{% endif %}", "line 1, column 4: unexpected {% endif %}"},
		{"wrong end tag", "{% if x %}{% endfor %}{% endif %}", "line 1, column 14: unexpected {% endfor %}"},
		{"unknown tag", "{% blah %}", `line 1, column 4: unknown tag "blah"`},
		{"tag with no name", "{% 1 %}", `line 1, column 4: expected a tag name but found "1"`},
		{"for without in", "{% for x y %}", `line 1, column 10: expected "in" but found "y"`},
		{"set without =", "{% set x 1 %}", `line 1, column 10: expected "=" but found "1"`},
		{"reserved word", "{{ if }}", `line 1, column 4: expected a value but found "if"`},
		{"reserved set name", "{% set if = 1 %}", `line 1, column 8: expected a name but found "if"`},
		{"reserved for name", "{% for in in x %}", `line 1, column 8: expected a name but found "in"`},
		{"list not closed", "{{ [1, 2 }}", `line 1, column 10: expected "," or "]" but found "}}"`},
		{"map without colon", "{{ {'a' 1} }}", `line 1, column 9: expected ":" but found "1"`},
		{"bad attribute", "{{ a.'b' }}", `line 1, column 6: expected a name after "." but found string "b"`},
		{"filter without name", "{{ a | 1 }}", `line 1, column 8: expected a name but found "1"`},
		{"plain after named", "{{ f(a=1, 2) }}", "line 1, column 11: a plain argument can't come after a named argument"},
		{"include without name", "{% include %}", `line 1, column 12: expected a value but found "%}"`},
		{"ignore without missing", `{% include "a" ignore %}`, `line 1, column 23: expected "missing" but found "%}"`},
		{"with without context", `{% include "a" with x %}`, `line 1, column 21: expected "context" but found "x"`},
		{"include extra word", `{% include "a" blah %}`, `line 1, column 16: expected "%}" but found "blah"`},
		{"block not closed", "{% block a %}x", "line 1, column 1: {% block %} is not closed, missing {% endblock %}"},
		{"block without name", "{% block %}", `line 1, column 10: expected a name but found "%}"`},
		{"wrong endblock name", "{% block a %}{% endblock b %}", `line 1, column 26: expected "a" but found "b"`},
		{"same block twice", "{% block a %}{% endblock %}\n{% if x %}{% block a %}{% endblock %}{% endif %}", `line 2, column 11: block "a" is already defined on line 1`},
		{"block inside itself", "{% block a %}{% block a %}{% endblock %}{% endblock %}", `line 1, column 14: block "a" is already defined on line 1`},
		{"autoescape without a value", "{% autoescape %}", `line 1, column 15: expected "true" or "false" but found "%}"`},
		{"autoescape misspelled", "{% autoescape ture %}", `line 1, column 15: expected "true" or "false" but found "ture"`},
		{"autoescape not closed", "{% autoescape true %}x", "line 1, column 1: {% autoescape %} is not closed, missing {% endautoescape %}"},
		{"extends without name", "{% extends %}", `line 1, column 12: expected a value but found "%}"`},
		{"extends after text", `hi {% extends "a" %}`, "line 1, column 4: {% extends %} must come first in the template, and only once"},
		{"extends twice", `{% extends "a" %}{% extends "b" %}`, "line 1, column 18: {% extends %} must come first in the template, and only once"},
		{"macro not closed", "{% macro f() %}", "line 1, column 1: {% macro %} is not closed, missing {% endmacro %}"},
		{"macro without brackets", "{% macro f %}", `line 1, column 12: expected "(" but found "%}"`},
		{"wrong endmacro name", "{% macro f() %}{% endmacro g %}", `line 1, column 28: expected "f" but found "g"`},
		{"parameter is not a name", "{% macro f(1) %}", `line 1, column 12: expected a name but found "1"`},
		{"parameter given twice", "{% macro f(a, a) %}", `line 1, column 15: parameter "a" is given twice`},
		{"parameter after a default", "{% macro f(a=1, b) %}", "line 1, column 17: a parameter without a default can't come after one with a default"},
		{"block in a macro", "{% macro f() %}{% if x %}{% block a %}", "line 1, column 26: {% block %} can't be inside a {% macro %}"},
		{"import without as", `{% import "a" %}`, `line 1, column 15: expected "as" but found "%}"`},
		{"from without import", `{% from "a" b %}`, `line 1, column 13: expected "import" but found "b"`},
		{"from without names", `{% from "a" import %}`, `line 1, column 20: expected a name but found "%}"`},
		{"number too big", "{{ 99999999999999999999 }}", "line 1, column 4: number is too big"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Template(test.source)
			if err == nil {
				t.Fatal("expected an error, got none")
			}
			if err.Error() != test.want {
				t.Errorf("\n got: %s\nwant: %s", err, test.want)
			}
		})
	}
}

// FuzzTemplate makes sure no input can make the parser panic.
func FuzzTemplate(f *testing.F) {
	seeds := []string{
		"", "{{ a }}", "{% if a %}{% elif b %}{% else %}{% endif %}",
		"{% for k, v in m if v %}{% else %}{% endfor %}", "{% set x = [1, {'a': 2}] %}",
		"{{ a.b[0][1:2](c, d=e) | f(1) is not g }}", "{{ a if b else -c ** 2 ~ 'x' }}",
		"{% extends 'a' %}{% block a %}{% block b %}{% endblock b %}{% endblock %}",
		"{% macro f(a, b=1) %}{% endmacro f %}{% import 'a' as b %}{% from 'a' import b, c as d %}",
		"{% autoescape false %}{% endautoescape %}",
		"{{ not a in b < c }}", "{% if %}", "{{ ( }}", "{{ f(a=) }}",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		_, _ = Template(source)
	})
}
