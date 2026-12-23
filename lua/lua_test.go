package lua

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kashifkhan0771/joseki"
	"github.com/kashifkhan0771/joseki/value"
	glua "github.com/yuin/gopher-lua"
)

type person struct {
	Name    string
	Friends []*person
	secret  string
}

func (p *person) Delete() string { return "deleted" }

func render(t *testing.T, env *joseki.Env, source string, data any) (string, error) {
	t.Helper()
	page, err := env.FromString(source)
	if err != nil {
		t.Fatal(err)
	}
	return page.RenderString(context.Background(), data)
}

// envWith makes an Env with the functions of a script.
func envWith(t *testing.T, source string, options Options) *joseki.Env {
	t.Helper()
	script, err := New("test.lua", source, options)
	if err != nil {
		t.Fatal(err)
	}
	env := joseki.New()
	script.AddTo(env)
	return env
}

// eval runs "return ..." and gives the result as a Go value.
func eval(code string, options Options, arguments ...any) (any, error) {
	script, err := New("test.lua", "function globals.f(a, b)\n"+code+"\nend", options)
	if err != nil {
		return nil, err
	}
	return script.call(globalKind, "f", arguments, options.AllowMethods)
}

func TestScript(t *testing.T) {
	env := envWith(t, `
		-- the example from the README
		filters.shout = function(text, mark) return text:upper() .. (mark or "!") end
		function filters.slugify(text)
			return (text:lower():gsub("[^a-z0-9]+", "-"):gsub("^%-+", ""):gsub("%-+$", ""))
		end
		function filters.bold(text) return safe("<b>" .. text .. "</b>") end
		function filters.names(people)
			local names = {}
			for i, p in ipairs(people) do names[i] = p.name end
			return names
		end
		function filters.same(x) return x end
		function tests.short(text) return #text < 4 end
		function tests.nothing() end
		function globals.add(a, b) return a + b end
		globals.site = {name = "Go & Lua", years = {2025, 2026}}
	`, Options{})
	ann := &person{Name: "Ann"}
	data := map[string]any{"ann": ann, "people": []*person{ann, {Name: "Bo"}}, "html": "<i>"}

	tests := []struct{ source, want string }{
		{"{{ 'hi' | shout }} {{ 'hi' | shout('?') }}", "HI! HI?"},
		{"{{ ' Hello, World -- 2! ' | slugify }}", "hello-world-2"},
		{"{{ html | shout('') }} {{ html | bold }}", "&lt;I&gt; <b><i></b>"},
		{"{{ people | names | join(' ') }}", "Ann Bo"},
		{"{{ (ann | same).name }} {{ (people | same)[1].Name }}", "Ann Bo"},
		{"{% if 'abc' is short %}yes{% endif %}{% if 'abcd' is not short %} no{% endif %}", "yes no"},
		{"{{ 'x' is nothing }}", "false"},
		{"{{ add(1, 2) }} {{ add(1.5, 1) }}", "3 2.5"},
		{"{{ site.name }} {{ site.years[1] }}", "Go &amp; Lua 2026"},
		{"[{{ missing | same }}]", "[]"},
	}
	for _, test := range tests {
		if got, err := render(t, env, test.source, data); err != nil || got != test.want {
			t.Errorf("%s\n got %q, %v\nwant %q", test.source, got, err, test.want)
		}
	}
}

func TestErrors(t *testing.T) {
	env := envWith(t, "function filters.bad(x)\n  return x.y.z\nend\nfunction filters.own() error('no luck') end\nfunction filters.func() return pairs end", Options{})
	tests := []struct{ source, want string }{
		{"{{ {} | bad }}", "filter bad: test.lua:2: "},
		{"{{ 1 | own }}", "filter own: test.lua:4: no luck"},
		{"{{ 1 | func }}", "can't use a Lua function in a template"},
		{"{{ 1 | own(a=1) }}", "named arguments don't work with Lua functions"},
	}
	for _, test := range tests {
		_, err := render(t, env, test.source, nil)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want %s", test.source, err, test.want)
		}
	}

	for source, want := range map[string]string{
		"x = = 1":                             "test.lua",
		"error('at start')":                   "test.lua:1: at start",
		"globals.x = {pairs}":                 "globals.x: can't use a Lua function in a template",
		"while true do end":                   "takes more than 1000000 steps",
		strings.Repeat(" ", maxSourceBytes+1): "longer than",
	} {
		if _, err := New("test.lua", source, Options{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.30s: got %v, want %s", source, err, want)
		}
	}
}

func TestReload(t *testing.T) {
	script, err := New("test.lua", "function filters.f(x) return x .. 1 end function filters.g(x) return x end", Options{})
	if err != nil {
		t.Fatal(err)
	}
	env := joseki.New()
	script.AddTo(env)
	expect := func(want string) {
		t.Helper()
		if got, err := render(t, env, "{{ 'v' | f }}", nil); err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
	expect("v1")
	if err := script.Reload("function filters.f(x) return x .. 2 end"); err != nil {
		t.Fatal(err)
	}
	expect("v2")
	if err := script.Reload("function filters.f(x) return"); err == nil {
		t.Error("a broken script must be an error")
	}
	expect("v2")
	if _, err := render(t, env, "{{ 'v' | g }}", nil); err == nil || !strings.Contains(err.Error(), "no longer has filters.g") {
		t.Errorf("got %v", err)
	}
}

func TestManyGoroutines(t *testing.T) {
	script, err := New("test.lua", "function filters.f(x) local s = 0 for i = 1, x do s = s + i end return s end", Options{})
	if err != nil {
		t.Fatal(err)
	}
	env := joseki.New()
	script.AddTo(env)
	page, err := env.FromString("{{ n | f }}")
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for n := range 20 {
		wait.Go(func() {
			for range 50 {
				got, err := page.RenderString(context.Background(), map[string]any{"n": n})
				if want := fmt.Sprint(n * (n + 1) / 2); err != nil || got != want {
					t.Errorf("got %q, %v, want %s", got, err, want)
				}
			}
		})
	}
	for range 20 {
		if err := script.Reload("function filters.f(x) return x * (x + 1) / 2 end"); err != nil {
			t.Error(err)
		}
	}
	wait.Wait()
}

func TestValues(t *testing.T) {
	when := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	ann := &person{Name: "Ann", secret: "x"}
	tests := []struct {
		input, want any
	}{
		{nil, nil},
		{value.Undefined{}, nil},
		{true, true},
		{uint8(3), int64(3)},
		{2.5, 2.5},
		{2.0, int64(2)},
		{"text", "text"},
		{joseki.SafeString("<b>"), "<b>"},
		{[]int{1, 2}, []any{int64(1), int64(2)}},
		{[]int{}, []any{}},
		{map[string]any{"a": []any{"b"}}, map[string]any{"a": []any{"b"}}},
		{map[int]string{7: "x"}, map[string]any{"7": "x"}},
		{when, when},
		{ann, ann},
		{(*person)(nil), nil},
	}
	for _, test := range tests {
		got, err := eval("return a", Options{}, test.input)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%#v: got %#v, %v, want %#v", test.input, got, err, test.want)
		}
	}
	if got, err := eval("return tostring(a)", Options{}, when); err != nil || got != when.String() {
		t.Errorf("tostring: got %v, %v", got, err)
	}

	loop := map[string]any{}
	loop["self"] = loop
	if _, err := eval("return a", Options{}, loop); err == nil {
		t.Error("a map inside itself must be an error")
	}
	if _, err := eval("local t = {} t.t = t return t", Options{}); err == nil {
		t.Error("a table inside itself must be an error")
	}
	if _, err := eval("return a.secret", Options{}, ann); err != nil {
		t.Errorf("a private field is missing, not an error: %v", err)
	}
}

// Code that is rewritten must do the same as before.
func TestLanguage(t *testing.T) {
	tests := []struct{ name, code string }{
		{"join", `return 1 .. "a" .. 2.5 .. "b"`},
		{"join many", "return " + strings.Repeat("'a' .. ", 170) + "'b'"},
		{"join takes one value", `local function f() return "x", "y" end return "a" .. f()`},
		{"join in arguments", `local function f(...) return select("#", ...) end return f("a" .. "b", "c" .. "d")`},
		{"join with a metatable", `local m = {__concat = function(x, y) return (type(x) == "table" and "T" or x) .. (type(y) == "table" and "T" or y) end}
			local t = setmetatable({}, m) return "a" .. t .. "b" .. 1`},
		{"set", `local t = {} t[1] = "a" t["b"] = "c" t[1 + 1] = "d" return t[1] .. t.b .. t[2]`},
		{"swap", `local t = {1, 2} t[1], t[2] = t[2], t[1] return t[1] .. t[2]`},
		{"swap with an index", `local i, t = 1, {"a", "b"} i, t[i] = i + 1, "z" return i .. t[1] .. t[2]`},
		{"more names than values", `local t, k = {}, "x" t[k], t.y, z = 1 return tostring(t.x) .. tostring(t.y) .. tostring(z)`},
		{"values from a call", `local function f() return 1, 2, 3 end local t = {} t[1], t[2] = f() return t[1] .. t[2]`},
		{"one value from a call", `local function f() return 1, 2 end local t = {} t[1] = f() return t[1]`},
		{"no value from a call", `local function f() end local t = {5} t[1] = f() return tostring(t[1])`},
		{"set once", `local n, t = 0, {} local function f() n = n + 1 return t end f()[n] = 1 f()[1] = 2 return n`},
		{"newindex", `local seen = "" local t = setmetatable({}, {__newindex = function(_, k, v) seen = seen .. k .. v end}) t[1] = "a" t["b"] = 2 return seen`},
		{"table", `local k = "x" local t = {1, 2, [k] = 3, y = 4, [10] = 5} return t[1] .. t[2] .. t.x .. t.y .. t[10]`},
		{"table with all values", `local function f() return 1, 2, 3 end return #{f()} .. #{f(), f()} .. #{(f())}`},
		{"varargs", `local function f(...) local t = {...} return #t end return f(1, 2, 3)`},
		{"closures", `local function counter() local n = 0 return function() n = n + 1 return n end end local c = counter() c() return c()`},
		{"loops", `local s = "" for i = 10, 1, -3 do s = s .. i end local i = 0 while i < 3 do i = i + 1 if i == 2 then break end end repeat i = i + 1 until i > 5 return s .. i`},
		{"goto", `local i = 1 ::top:: i = i * 2 if i < 50 then goto top end return i`},
		{"pairs", `local s = 0 for k, v in pairs({1, 2, x = 3}) do s = s + v end return s`},
		{"table functions", `local t = {3, 1, 2} table.insert(t, 5) table.insert(t, 1, 9) table.sort(t, function(a, b) return a > b end) table.remove(t) return table.concat(t, ",") .. table.concat(t, "", 2, 3)`},
		{"text functions", `return ("aBc"):upper() .. ("aBc"):lower() .. ("abc"):reverse() .. ("ab"):rep(3) .. ("abc"):sub(-2) .. ("abc"):len() .. ("x"):rep(-1)`},
		{"format", `return string.format("%5.2f|%d|%s|%-5s|%x|%%|%05d|%g", 3.14159, 42, "hi", "a", 255, 7, 0.5)`},
		{"pcall", `local ok, message = pcall(error, "x", 0) return tostring(ok) .. message`},
		{"unpack", `return (select(2, unpack({1, 2, 3})))`},
		{"math", `return math.floor(2.7) + math.max(1, 5) + math.abs(-3)`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := eval(test.code, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if want := plainLua(t, test.code); fmt.Sprint(got) != want {
				t.Errorf("got %v, plain Lua gives %v", got, want)
			}
		})
	}
}

// plainLua runs code with the Lua library alone.
func plainLua(t *testing.T, code string) string {
	t.Helper()
	l := glua.NewState()
	defer l.Close()
	if err := l.DoString(code); err != nil {
		t.Fatalf("plain Lua: %v", err)
	}
	return l.Get(-1).String()
}

func TestPatterns(t *testing.T) {
	tests := []struct{ code, want string }{
		{`return ("hello world"):find("o w")`, "5"},
		{`return ("a.b"):find(".", 1, true)`, "2"},
		{`return ("hello"):find("l+")`, "3"},
		{`return ("hello"):find("xyz") == nil`, "true"},
		{`return ("hello"):find("", 10) == nil`, "true"},
		{`return ("hello"):match("^(h)(.-)o$")`, "h"},
		{`return select(2, ("hello"):match("^(h)(.-)o$"))`, "ell"},
		{`return ("key = value"):match("^(%w+)%s*=%s*(%w+)$")`, "key"},
		{`return ("  trim  "):match("^%s*(.-)%s*$")`, "trim"},
		{`return ("f(a(b)c)d"):match("%b()")`, "(a(b)c)"},
		{`return ("THE (quick) fox"):find("%f[%a]%a+%f[%A]", 5)`, "6"},
		{`return ("abcabc"):match("(abc)%1")`, "abc"},
		{`return ("hello"):match("()ll()")`, "3"},
		{`return ("2026-12-23"):match("%d+-(%d+)")`, "12"},
		{`return ("a]b"):match("[]]")`, "]"},
		{`return ("a-b"):match("[a%-]+")`, "a-"},
		{`return ("abc"):match("[^a-b]")`, "c"},
		{`return ("hello"):gsub("l", "L")`, "heLLo"},
		{`return ("hello"):gsub("l", "L", 1)`, "heLlo"},
		{`return select(2, ("hello"):gsub("l", "L"))`, "2"},
		{`return ("hello world"):gsub("(%w+) (%w+)", "%2 %1")`, "world hello"},
		{`return ("hello"):gsub("%w", "%0%0")`, "hheelllloo"},
		{`return ("abc"):gsub("", "-")`, "-a-b-c-"},
		{`return ("$name is $age"):gsub("%$(%w+)", {name = "Ann", age = 5})`, "Ann is 5"},
		{`return ("$name $x"):gsub("%$(%w+)", {name = "Ann"})`, "Ann $x"},
		{`return ("abc"):gsub("%w", function(c) if c ~= "b" then return c .. c end end)`, "aabcc"},
		{`return ("50%"):gsub("%%", "%% off")`, "50% off"},
		{`return ("aaa"):gsub("^a", "b")`, "baa"},
		{`local s = "" for k, v in ("a=1, b=2"):gmatch("(%w+)=(%w+)") do s = s .. k .. v end return s`, "a1b2"},
		{`local n = 0 for _ in ("abc"):gmatch("") do n = n + 1 end return n`, "4"},
		{`return ("ab"):match("a?a?a?ab")`, "ab"},
	}
	for _, test := range tests {
		if got, err := eval(test.code, Options{}); err != nil || fmt.Sprint(got) != test.want {
			t.Errorf("%s: got %v, %v, want %s", test.code, got, err, test.want)
		}
	}

	for _, pattern := range []string{"%", "[a", "(a", ".)", "%b", "%bx", "%1", "(%1)", "%f", "%fa", "[%", "[^", "[", strings.Repeat("(a)", 33), strings.Repeat("a?", 300)} {
		if _, err := eval("return a:find(b)", Options{}, strings.Repeat("a", 300), pattern); err == nil || !strings.Contains(err.Error(), "bad pattern") {
			t.Errorf("%.20s: got %v, want a bad pattern error", pattern, err)
		}
	}
}

func TestLimits(t *testing.T) {
	tests := []struct{ name, code string }{
		{"loop without end", "while true do end"},
		{"catching the error", "while true do pcall(function() while true do end end) end"},
		{"catching with a handler", "while true do xpcall(function() while true do end end, function() while true do end end) end"},
		{"doubling text", "local s = 'x' while true do s = s .. s end"},
		{"doubling with gsub", "local s = 'xx' while true do s = s:gsub('x', 'xx') end"},
		{"doubling with a capture", "local s = 'x' while true do s = s:gsub('.*', '%0%0', 1) end"},
		{"doubling with format", "local s = 'x' while true do s = string.format('%s%s', s, s) end"},
		{"doubling with concat", "local s = 'x' while true do s = table.concat({s, s}) end"},
		{"rep", "return ('x'):rep(1e10)"},
		{"rep without end", "return ('x'):rep(math.huge)"},
		{"far index", "local t = {} t[60000000] = 1"},
		{"far index in a table", "local n = 60000000 return {[n] = 1}"},
		{"far index with a fixed number", "return {[60000000] = 1}"},
		{"far index in a swap", "local t, x = {} x, t[60000000] = 1, 2"},
		{"many tables", "local t = {} for i = 1, 1e9 do t[i] = {} end"},
		{"many keys", "local t = {} for i = 1, 1e9 do t['k' .. i] = i end"},
		{"slow pattern", "return ('a'):rep(100):find(('a*'):rep(20) .. 'b')"},
		{"slow pattern with captures", "return ('a'):rep(1000):match('(.-)(.-)(.-)(.-)(.-)b')"},
		{"huge result", "local t = {} for i = 1, 50 do t = {t, t} end return t"},
		{"slow insert", "local t = {} while true do table.insert(t, 1, 1) end"},
		{"join over a long range", "local t = setmetatable({}, {}) for i = 1, 1e5 do t[i] = 'a' end while true do table.concat(t) end"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			start := time.Now()
			_, err := eval(test.code, Options{})
			if !errors.Is(err, ErrLimit) {
				t.Errorf("got %v, want ErrLimit", err)
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("took %v", took)
			}
		})
	}

	// stopped too, by limits of Lua itself
	for _, code := range []string{
		"local function f() return 1 + f() end return f()",
		"return unpack({}, 1, 1e9)",
		"return ('x'):rep(1e6):byte(1, -1)",
		"local t = setmetatable({}, {}) getmetatable(t).__index = function(_, k) return t[k] end return t.x",
		"return string.format('%999999999d', 1)",
		"return string.format('%*d', 999999999, 1)",
	} {
		if _, err := eval(code, Options{}); err == nil {
			t.Errorf("%s: want an error", code)
		}
	}

	_, err := eval("while true do end", Options{MaxInstructions: 1 << 60, Timeout: 20 * time.Millisecond})
	if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "longer than 20ms") {
		t.Errorf("got %v", err)
	}
	if _, err := New("deep.lua", "x = "+strings.Repeat("-(", 10_000)+"1"+strings.Repeat(")", 10_000), Options{}); err == nil {
		t.Error("deep code must be an error")
	}
	if _, err := New("deep.lua", "x = 1"+strings.Repeat("+1", 100_000), Options{}); err == nil {
		t.Error("a long sum must be an error")
	}
}

// Memory a script keeps in its variables must not grow with every call.
func TestKeptMemory(t *testing.T) {
	script, err := New("test.lua", "local kept = {} function globals.f() kept[#kept + 1] = ('x'):rep(100000) return #kept end", Options{MaxMemoryBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		kept, err := script.call(globalKind, "f", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if kept.(int64) > 11 {
			t.Fatalf("the script keeps %v texts of 100 KB", kept)
		}
	}
}

func TestEscape(t *testing.T) {
	names := []string{
		"os", "io", "debug", "package", "coroutine", "channel", "require", "module", "load", "loadstring",
		"loadfile", "dofile", "getfenv", "setfenv", "rawset", "_G", "newproxy", "collectgarbage", "print",
		"_printregs", "string.dump", "math.randomseed", "table.getn",
	}
	for _, name := range names {
		if got, err := eval("return "+name+" == nil", Options{}); err != nil || got != true {
			t.Errorf("%s is there: %v, %v", name, got, err)
		}
	}

	// a new version of the Lua library must not bring in new functions unseen
	got, err := eval(`local n = 0
		for _, library in ipairs({string, table, math}) do for _ in pairs(library) do n = n + 1 end end
		return n`, Options{})
	if want := len(stringNames) + 9 + 1 + len(tableNames) + 2 + len(mathNames); err != nil || got != int64(want) {
		t.Errorf("got %v functions, %v, want %d", got, err, want)
	}

	ann := &person{Name: "Ann"}
	for _, code := range []string{"return a.delete", "return a.Delete()", "return a:Delete()"} {
		if _, err := eval(code, Options{}, ann); err == nil || !strings.Contains(err.Error(), "can't be called") {
			t.Errorf("%s: got %v, want an error about methods", code, err)
		}
	}
	if got, err := eval("return a.delete", Options{AllowMethods: true}, ann); err != nil || got != "deleted" {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := eval("return getmetatable(a)", Options{}, ann); err != nil || got != false {
		t.Errorf("the metatable of Go values must be hidden, got %v, %v", got, err)
	}

	// the sandbox of the templates wins over AllowMethods
	env := envWith(t, "function filters.f(x) return x.delete end", Options{AllowMethods: true})
	env.SetSandbox(joseki.Sandbox{})
	if _, err := render(t, env, "{{ ann | f }}", map[string]any{"ann": ann}); err == nil {
		t.Error("the sandbox must stop methods in Lua filters")
	}
}

// FuzzScript makes sure no script can crash the program or run for long.
func FuzzScript(f *testing.F) {
	f.Add("return a .. b")
	f.Add("local t = {a, [b] = 1} t[a], t[2] = t[2], a return t")
	f.Add("for k, v in a:gmatch('(%w+)=(%w*)') do b = b .. k end return (a:gsub('%s+', b))")
	f.Add("return string.format('%5.2f %s %q', 1, a, b)")
	f.Add("return setmetatable({}, {__concat = function(x, y) return y end}) .. a")
	f.Fuzz(func(t *testing.T, code string) {
		start := time.Now()
		_, _ = eval(code, Options{MaxInstructions: 10_000, MaxMemoryBytes: 1 << 20, Timeout: 100 * time.Millisecond}, "x=1 y=2", "b")
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("took %v", took)
		}
	})
}

// FuzzPattern makes sure no pattern can crash the matcher.
func FuzzPattern(f *testing.F) {
	f.Add("hello world", "(%w+) (%w+)")
	f.Add("f(a(b))", "%b()%f[%a][^]a-z%d]-$")
	f.Fuzz(func(t *testing.T, text, pattern string) {
		_, err := eval("a:find(b) a:gsub(b, '%0') for _ in a:gmatch(b) do end", Options{MaxInstructions: 100_000}, text, pattern)
		if err != nil && !errors.Is(err, ErrLimit) && !strings.Contains(err.Error(), "bad pattern") {
			t.Errorf("%q: %v", pattern, err)
		}
	})
}
