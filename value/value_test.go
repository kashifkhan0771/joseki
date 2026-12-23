package value

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kashifkhan0771/joseki/escape"
)

type inner struct {
	City string
}

type person struct {
	Name   string
	Nick   string `joseki:"nickname"`
	age    int    // not exported, so templates can't see it
	Home   *inner
	*inner // embedded pointer, may be nil
}

func (p person) Hello() string            { return "hello " + p.Name }
func (p person) Greet(word string) string { return word + " " + p.Name }
func (p *person) Shout() string           { return p.Name + "!" }
func (p person) Broken() (string, error)  { return "", errors.New("broken") }

func TestAttribute(t *testing.T) {
	someone := person{Name: "Ann", Nick: "annie", age: 30, Home: &inner{City: "Oslo"}}

	tests := []struct {
		name   string
		object any
		key    string
		want   any
	}{
		{"exact field", someone, "Name", "Ann"},
		{"lower case finds Name", someone, "name", "Ann"},
		{"tag", someone, "nickname", "annie"},
		{"hidden field is missing", someone, "age", Undefined{Name: "age"}},
		{"method with no arguments is called", someone, "hello", "hello Ann"},
		{"pointer method on a value", someone, "shout", "Ann!"},
		{"pointer method on a pointer", &someone, "shout", "Ann!"},
		{"field through pointer", &someone, "name", "Ann"},
		{"nil embedded pointer", someone, "City", Undefined{Name: "City"}},
		{"unknown", someone, "nope", Undefined{Name: "nope"}},
		{"map", map[string]int{"a": 1}, "a", 1},
		{"map missing", map[string]int{"a": 1}, "b", Undefined{Name: "b"}},
		{"map with any keys", map[any]any{"a": 1}, "a", 1},
		{"map with int keys", map[int]string{1: "x"}, "a", Undefined{Name: "a"}},
		{"nil", nil, "a", Undefined{Name: "a"}},
		{"undefined", Undefined{Name: "x"}, "a", Undefined{Name: "a"}},
		{"nil pointer", (*person)(nil), "name", Undefined{Name: "name"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Attribute(test.object, test.key, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestAttributeMethods(t *testing.T) {
	someone := person{Name: "Ann"}

	// a method that takes arguments comes back as a function
	greet, err := Attribute(someone, "greet", nil)
	if err != nil {
		t.Fatal(err)
	}
	if greet.(func(string) string)("hi") != "hi Ann" {
		t.Error("greet did not work")
	}

	// an error from a method comes through
	if _, err := Attribute(someone, "broken", nil); err == nil || err.Error() != "broken" {
		t.Errorf("got %v, want the method's error", err)
	}
}

func TestIndexAndSlice(t *testing.T) {
	list := []string{"a", "b", "c"}
	tests := []struct {
		name string
		got  func() (any, error)
		want any
	}{
		{"index", func() (any, error) { return Index(list, int64(1), nil) }, "b"},
		{"negative index", func() (any, error) { return Index(list, int64(-1), nil) }, "c"},
		{"out of range", func() (any, error) { return Index(list, int64(5), nil) }, Undefined{Name: "5"}},
		{"string index", func() (any, error) { return Index("héllo", int64(1), nil) }, "é"},
		{"map int key", func() (any, error) { return Index(map[int]string{2: "two"}, int64(2), nil) }, "two"},
		{"struct by string", func() (any, error) { return Index(person{Name: "Ann"}, "name", nil) }, "Ann"},
		{"slice", func() (any, error) { return Slice(list, int64(1), nil) }, []any{"b", "c"}},
		{"slice negative", func() (any, error) { return Slice(list, nil, int64(-1)) }, []any{"a", "b"}},
		{"slice out of range", func() (any, error) { return Slice(list, int64(5), int64(9)) }, []any{}},
		{"slice backwards", func() (any, error) { return Slice(list, int64(2), int64(1)) }, []any{}},
		{"slice string", func() (any, error) { return Slice("héllo", int64(1), int64(3)) }, "él"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.got()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestIsTrue(t *testing.T) {
	var nilPointer *person
	falseValues := []any{nil, Undefined{}, false, 0, int8(0), uint(0), 0.0, "", []int{}, map[string]int{}, nilPointer}
	trueValues := []any{true, 1, -1, 0.5, "a", []int{1}, map[string]int{"a": 1}, person{}, &person{}}

	for _, v := range falseValues {
		if IsTrue(v) {
			t.Errorf("%#v should be false", v)
		}
	}
	for _, v := range trueValues {
		if !IsTrue(v) {
			t.Errorf("%#v should be true", v)
		}
	}
}

func TestToString(t *testing.T) {
	tests := []struct {
		input any
		want  string
	}{
		{nil, ""},
		{Undefined{}, ""},
		{"text", "text"},
		{42, "42"},
		{true, "true"},
		{3.0, "3.0"},
		{2.5, "2.5"},
		{float32(0.5), "0.5"},
		{1e20, "1e+20"},
		{0.00001, "1e-05"},
		{math.Inf(1), "inf"},
		{[]any{1, "a"}, "[1 a]"},
		{errors.New("oops"), "oops"},
	}
	for _, test := range tests {
		if got := ToString(test.input); got != test.want {
			t.Errorf("ToString(%#v) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestEqualAndCompare(t *testing.T) {
	type color string

	equal := [][2]any{{1, int64(1)}, {1, 1.0}, {uint8(3), 3}, {"a", color("a")}, {nil, nil}, {Undefined{}, Undefined{Name: "x"}}, {[]int{1}, []int{1}}, {[]any{int64(1), "a"}, []any{1, "a"}}, {[]int{1, 2}, [2]int64{1, 2}}}
	notEqual := [][2]any{{1, "1"}, {nil, Undefined{}}, {true, 1}, {"a", "b"}, {[]int{1}, []int{1, 2}}, {[]int{1}, []int{2}}}
	for _, pair := range equal {
		if !Equal(pair[0], pair[1]) {
			t.Errorf("%#v should equal %#v", pair[0], pair[1])
		}
	}
	for _, pair := range notEqual {
		if Equal(pair[0], pair[1]) {
			t.Errorf("%#v should not equal %#v", pair[0], pair[1])
		}
	}

	if order, _ := Compare(1, 2.5); order != -1 {
		t.Errorf("1 < 2.5: got %d", order)
	}
	if order, _ := Compare("b", "a"); order != 1 {
		t.Errorf("b > a: got %d", order)
	}
	if _, err := Compare(1, "a"); err == nil || err.Error() != "can't compare integer and string" {
		t.Errorf("got %v", err)
	}
}

func TestCall(t *testing.T) {
	add := reflect.ValueOf(func(a int, b float32) float64 { return float64(a) + float64(b) })
	join := reflect.ValueOf(func(separator string, parts ...string) string {
		result := ""
		for i, part := range parts {
			if i > 0 {
				result += separator
			}
			result += part
		}
		return result
	})
	failing := reflect.ValueOf(func() (int, error) { return 0, errors.New("failed") })
	panicking := reflect.ValueOf(func() int { panic("boom") })
	noResult := reflect.ValueOf(func() {})

	tests := []struct {
		name      string
		function  reflect.Value
		arguments []any
		want      any
		wantError string
	}{
		{"numbers are converted", add, []any{int64(2), 0.5}, 2.5, ""},
		{"variadic", join, []any{"-", "a", "b", int64(3)}, "a-b-3", ""},
		{"variadic with none", join, []any{"-"}, "", ""},
		{"too few", add, []any{int64(1)}, nil, "function takes 2 arguments, got 1"},
		{"wrong type", add, []any{[]int{}, 1}, nil, "argument 1: can't use list as int"},
		{"error result", failing, nil, nil, "failed"},
		{"panic", panicking, nil, nil, "function panicked: boom"},
		{"no result", noResult, nil, nil, "function must return one value, or a value and an error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Call(test.function, test.arguments)
			if test.wantError != "" {
				if err == nil || err.Error() != test.wantError {
					t.Fatalf("got error %v, want %q", err, test.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Errorf("got %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestBind(t *testing.T) {
	arguments := Arguments{Positional: []any{1}, Named: map[string]any{"end": "!"}}
	values, err := arguments.Bind("length", "killwords", "end")
	if err != nil {
		t.Fatal(err)
	}
	want := []any{1, Undefined{Name: "killwords"}, "!"}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("got %#v, want %#v", values, want)
	}

	errorCases := []struct {
		arguments Arguments
		want      string
	}{
		{Arguments{Positional: []any{1, 2}}, "takes at most 1 arguments, got 2"},
		{Arguments{Named: map[string]any{"nope": 1}}, `unknown argument "nope"`},
		{Arguments{Positional: []any{1}, Named: map[string]any{"size": 2}}, `argument "size" is given twice`},
	}
	for _, test := range errorCases {
		if _, err := test.arguments.Bind("size"); err == nil || err.Error() != test.want {
			t.Errorf("got %v, want %q", err, test.want)
		}
	}
}

func TestTextSize(t *testing.T) {
	loop := map[string]any{}
	loop["self"] = loop
	person := person{Name: "Ann"}

	// never less than the real text, or a big value could slip through
	for _, v := range []any{
		nil, []any{nil, Undefined{Name: "x"}, []any{}, map[string]any{}}, true, 12345, -math.MaxFloat64 / 3, []any{math.MinInt64}, 1.5, "héllo", escape.SafeString("<b>"), []any{"a", []any{"b"}}, []string{"a", "bcd"},
		map[string]any{"key": "value"}, map[int]string{1: "one"}, person, &person, []any{&person, person},
		time.Unix(0, 0), []time.Duration{time.Hour}, errors.New("failed"),
	} {
		if size, text := TextSize(v, 10_000), ToString(v); size < len(text) || size > 10_000 {
			t.Errorf("TextSize(%#v) = %d, but the text has %d bytes", v, size, len(text))
		}
	}

	// it stops early for a value that is too big, or never ends
	for _, v := range []any{strings.Repeat("a", 101), make([]int, 1_000_000), loop} {
		if size := TextSize(v, 100); size <= 100 {
			t.Errorf("TextSize = %d, want more than 100", size)
		}
	}
}

func TestCompareTimes(t *testing.T) {
	early := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	sameMoment := early.In(time.FixedZone("PKT", 5*3600))

	if order, err := Compare(early, &late); order != -1 || err != nil {
		t.Errorf("got %d, %v, want -1", order, err)
	}
	if order, err := Compare(late, early); order != 1 || err != nil {
		t.Errorf("got %d, %v, want 1", order, err)
	}
	if !Equal(early, sameMoment) || Equal(early, late) {
		t.Error("times must be equal only when they are the same moment")
	}
	if _, err := Compare(early, 1); err == nil {
		t.Error("a time and a number can't be compared")
	}
}

type link struct {
	URL     string
	ID      int
	Id      int
	HomeURL string
}

func (link) HTML() string { return "<a>" }

func TestUpperCaseNames(t *testing.T) {
	object := link{URL: "/x", ID: 1, Id: 2, HomeURL: "/home"}
	tests := []struct {
		name string
		want any
	}{
		{"url", "/x"},
		{"URL", "/x"},
		{"Url", "/x"},
		{"html", "<a>"},
		{"id", 2}, // Id is closer to the written name than ID
		{"ID", 1},
		{"homeURL", "/home"},
		{"homeUrl", Undefined{Name: "homeUrl"}},
	}
	for _, test := range tests {
		got, err := Attribute(object, test.name, nil)
		if err != nil || got != test.want {
			t.Errorf("%s: got %v, %v, want %v", test.name, got, err, test.want)
		}
		// the checker must agree with rendering
		if _, found, _ := AttributeType(reflect.TypeOf(object), test.name); found == IsUndefined(got) {
			t.Errorf("%s: AttributeType says found is %v", test.name, found)
		}
	}
	if _, found := Method(object, "html"); !found {
		t.Error("html() should find the method HTML")
	}
}
