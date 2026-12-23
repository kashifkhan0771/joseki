package filters

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/value"
)

// arguments builds filter arguments: positional values, plus named ones from a map.
func arguments(named map[string]any, positional ...any) value.Arguments {
	return value.Arguments{Positional: positional, Named: named}
}

type item struct {
	Name string
	Age  int
}

func TestFilters(t *testing.T) {
	people := []item{{"bob", 30}, {"Ann", 25}, {"cy", 40}}

	tests := []struct {
		name      string
		filter    string
		input     any
		arguments value.Arguments
		want      any
	}{
		{"upper", "upper", "abc", arguments(nil), "ABC"},
		{"lower", "lower", "ABC", arguments(nil), "abc"},
		{"title", "title", "hello wORLD-wide (big)", arguments(nil), "Hello World-Wide (Big)"},
		{"trim", "trim", "  hi  ", arguments(nil), "hi"},
		{"trim chars", "trim", "--hi--", arguments(nil, "-"), "hi"},
		{"replace", "replace", "a-b-c", arguments(nil, "-", "+"), "a+b+c"},
		{"replace count", "replace", "a-b-c", arguments(nil, "-", "+", 1), "a+b-c"},
		{"truncate short", "truncate", "hello", arguments(nil, 3), "hello"},
		{"truncate words", "truncate", "hello big world", arguments(nil, 9, false, "...", 0), "hello..."},
		{"truncate killwords", "truncate", "hello big world", arguments(nil, 9, true, "...", 0), "hello ..."},
		{"truncate named", "truncate", "hello big world", arguments(map[string]any{"length": 9, "leeway": 0}), "hello..."},
		{"truncate huge length", "truncate", "hello", arguments(nil, int64(math.MaxInt64)), "hello"},
		{"truncate negative leeway", "truncate", "hello", arguments(nil, 50, true, "", -100), "hello"},
		{"urlencode string", "urlencode", "a b/c&d", arguments(nil), "a%20b/c%26d"},
		{"urlencode map", "urlencode", map[string]any{"q": "a b", "n": 1}, arguments(nil), "n=1&q=a+b"},

		{"escape", "escape", `<a b="c">&'`, arguments(nil), escape.SafeString("&lt;a b=&#34;c&#34;&gt;&amp;&#39;")},
		{"escape number", "e", 5, arguments(nil), escape.SafeString("5")},
		{"escape safe text", "e", escape.SafeString("<b>"), arguments(nil), escape.SafeString("<b>")},
		{"safe", "safe", "<b>", arguments(nil), escape.SafeString("<b>")},
		{"trim keeps safe", "trim", escape.SafeString(" <b> "), arguments(nil), escape.SafeString("<b>")},
		{"trim chars drops safe", "trim", escape.SafeString("<b>"), arguments(nil, "<"), "b>"},
		{"string keeps safe", "string", escape.SafeString("<b>"), arguments(nil), escape.SafeString("<b>")},
		{"upper drops safe", "upper", escape.SafeString("&lt;"), arguments(nil), "&LT;"},
		{"join safe item", "join", []any{"<", escape.SafeString("<br>")}, arguments(nil, "&"), escape.SafeString("&lt;&amp;<br>")},
		{"join safe separator", "join", []any{"<", ">"}, arguments(nil, escape.SafeString("<br>")), escape.SafeString("&lt;<br>&gt;")},

		{"default missing", "default", value.Undefined{}, arguments(nil, "x"), "x"},
		{"default keeps empty", "default", "", arguments(nil, "x"), ""},
		{"default boolean", "default", "", arguments(nil, "x", true), "x"},
		{"default none kept", "default", nil, arguments(nil, "x"), nil},
		{"round", "round", 2.567, arguments(nil, 2), 2.57},
		{"round default", "round", 2.5, arguments(nil), 3.0},
		{"round floor", "round", 2.567, arguments(nil, 1, "floor"), 2.5},
		{"round integer", "round", 3, arguments(nil), 3.0},
		{"int from float", "int", 3.9, arguments(nil), int64(3)},
		{"int from text", "int", " 42 ", arguments(nil), int64(42)},
		{"int from float text", "int", "3.7", arguments(nil), int64(3)},
		{"int base", "int", "ff", arguments(nil, 0, 16), int64(255)},
		{"int fallback", "int", "abc", arguments(nil, 7), 7},
		{"int bool", "int", true, arguments(nil), int64(1)},
		{"float", "float", "1.5", arguments(nil), 1.5},
		{"float fallback", "float", "x", arguments(nil), 0.0},
		{"string", "string", 3.0, arguments(nil), "3.0"},

		{"length list", "length", []int{1, 2}, arguments(nil), int64(2)},
		{"length text", "length", "héllo", arguments(nil), int64(5)},
		{"length missing", "length", value.Undefined{}, arguments(nil), int64(0)},
		{"list from text", "list", "ab", arguments(nil), []any{"a", "b"}},
		{"first", "first", []int{1, 2}, arguments(nil), 1},
		{"first empty", "first", []int{}, arguments(nil), value.Undefined{}},
		{"last", "last", "abc", arguments(nil), "c"},
		{"join", "join", []any{1, "a", 2.0}, arguments(nil, ", "), "1, a, 2.0"},
		{"join attribute", "join", people, arguments(map[string]any{"attribute": "name"}, "/"), "bob/Ann/cy"},
		{"reverse text", "reverse", "abc", arguments(nil), "cba"},
		{"reverse list", "reverse", []int{1, 2, 3}, arguments(nil), []any{3, 2, 1}},
		{"sort ignores case", "sort", []string{"b", "C", "a"}, arguments(nil), []any{"a", "b", "C"}},
		{"sort case sensitive", "sort", []string{"b", "C", "a"}, arguments(map[string]any{"case_sensitive": true}), []any{"C", "a", "b"}},
		{"sort reverse", "sort", []int{2, 3, 1}, arguments(nil, true), []any{3, 2, 1}},
		{"sort attribute", "sort", people, arguments(map[string]any{"attribute": "age"}), []any{people[1], people[0], people[2]}},
	}

	builtin := Builtin()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := builtin[test.filter](test.input, test.arguments)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestFilterErrors(t *testing.T) {
	tests := []struct {
		filter    string
		input     any
		arguments value.Arguments
		want      string
	}{
		{"upper", "a", arguments(nil, 1), "takes at most 0 arguments, got 1"},
		{"round", "a", arguments(nil), "round needs a number, got string"},
		{"round", 1.5, arguments(nil, 0, "up"), `round method must be "common", "ceil" or "floor", got "up"`},
		{"round", 1.5, arguments(nil, "2"), "precision must be a whole number, got string"},
		{"length", 5, arguments(nil), "length needs a list, map or string, got integer"},
		{"sort", []any{1, "a"}, arguments(nil), "can't compare string and integer"},
		{"truncate", "hello world", arguments(nil, 2), "length must be at least the length of end (3)"},
		{"replace", "abc", arguments(nil, "a"), "replace needs the old and the new text"},
	}
	builtin := Builtin()
	for _, test := range tests {
		t.Run(test.filter, func(t *testing.T) {
			_, err := builtin[test.filter](test.input, test.arguments)
			if err == nil || err.Error() != test.want {
				t.Errorf("got %v, want %q", err, test.want)
			}
		})
	}
}

func TestTests(t *testing.T) {
	var nilPointer *item
	tests := []struct {
		test      string
		input     any
		arguments value.Arguments
		want      bool
	}{
		{"defined", 1, arguments(nil), true},
		{"defined", value.Undefined{}, arguments(nil), false},
		{"undefined", value.Undefined{}, arguments(nil), true},
		{"none", nil, arguments(nil), true},
		{"none", nilPointer, arguments(nil), true},
		{"none", value.Undefined{}, arguments(nil), false},
		{"boolean", false, arguments(nil), true},
		{"true", true, arguments(nil), true},
		{"true", 1, arguments(nil), false},
		{"false", false, arguments(nil), true},
		{"number", 1.5, arguments(nil), true},
		{"number", true, arguments(nil), false},
		{"integer", uint8(1), arguments(nil), true},
		{"integer", 1.0, arguments(nil), false},
		{"float", 1.0, arguments(nil), true},
		{"string", "a", arguments(nil), true},
		{"mapping", map[string]int{}, arguments(nil), true},
		{"iterable", "ab", arguments(nil), true},
		{"iterable", 5, arguments(nil), false},
		{"iterable", value.Undefined{}, arguments(nil), false},
		{"sequence", []int{}, arguments(nil), true},
		{"sequence", map[string]int{}, arguments(nil), false},
		{"even", 4, arguments(nil), true},
		{"odd", 3, arguments(nil), true},
		{"odd", -3, arguments(nil), true},
		{"divisibleby", 9, arguments(nil, 3), true},
		{"divisibleby", 10, arguments(nil, 3), false},
		{"lower", "abc", arguments(nil), true},
		{"upper", "aBC", arguments(nil), false},
	}
	builtin := BuiltinTests()
	for _, test := range tests {
		got, err := builtin[test.test](test.input, test.arguments)
		if err != nil {
			t.Errorf("%s(%#v): %v", test.test, test.input, err)
			continue
		}
		if got != test.want {
			t.Errorf("%s(%#v) = %v, want %v", test.test, test.input, got, test.want)
		}
	}

	if _, err := builtin["even"](1.5, arguments(nil)); err == nil || err.Error() != "even needs a whole number, got float" {
		t.Errorf("got %v", err)
	}
	if _, err := builtin["divisibleby"](1, arguments(nil, 0)); err == nil || err.Error() != "can't divide by zero" {
		t.Errorf("got %v", err)
	}
}

func TestMakeFilterAndTest(t *testing.T) {
	repeat, err := MakeFilter(strings.Repeat)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repeat("ab", arguments(nil, int64(3)))
	if err != nil || got != "ababab" {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := repeat("ab", arguments(map[string]any{"count": 3})); err == nil {
		t.Error("named arguments should fail for Go functions")
	}

	failing, _ := MakeFilter(func(s string) (string, error) { return "", errors.New("bad input") })
	if _, err := failing("x", arguments(nil)); err == nil || err.Error() != "bad input" {
		t.Errorf("got %v", err)
	}

	badFunctions := map[string]any{
		"not a function": "nope",
		"no input":       func() string { return "" },
		"no result":      func(string) {},
	}
	for name, function := range badFunctions {
		if _, err := MakeFilter(function); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}

	isShort, err := MakeTest(func(s string) bool { return len(s) < 3 })
	if err != nil {
		t.Fatal(err)
	}
	if short, _ := isShort("ab", arguments(nil)); !short {
		t.Error("ab should be short")
	}
	if _, err := MakeTest(func(s string) string { return s }); err == nil {
		t.Error("a test must return a bool")
	}
}
