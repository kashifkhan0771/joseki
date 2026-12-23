package lua

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kashifkhan0771/joseki/escape"
	glua "github.com/yuin/gopher-lua"
)

// Scripts get only the functions named here, so a new version of the Lua
// library can't add one that reaches out of the sandbox. Not here on purpose:
//   - os, io, debug, require, dofile and load: they reach files or run code
//     that was not rewritten, so it would not be checked
//   - _G, getfenv, setfenv and rawset: they could go around our own functions
//   - math.randomseed: it changes random numbers for the whole program
var (
	baseNames = []string{
		"assert", "error", "getmetatable", "ipairs", "next", "pairs", "pcall", "rawequal",
		"rawget", "select", "setmetatable", "tonumber", "tostring", "type", "unpack", "xpcall",
	}
	mathNames = []string{
		"abs", "acos", "asin", "atan", "atan2", "ceil", "cos", "cosh", "deg", "exp", "floor",
		"fmod", "frexp", "ldexp", "log", "log10", "max", "min", "modf", "pow", "rad", "random",
		"sin", "sinh", "sqrt", "tan", "tanh", "huge", "pi",
	}
	stringNames = []string{"byte", "char", "len", "sub"}
	tableNames  = []string{"remove", "sort"}
)

// openLibraries puts the allowed functions in the state.
func (s *state) openLibraries() {
	l := s.lua
	open := func(library glua.LGFunction) *glua.LTable {
		l.Push(l.NewFunction(library))
		l.Call(0, 1)
		table := l.CheckTable(-1)
		l.Pop(1)
		return table
	}
	base := open(glua.OpenBase)
	mathTable, stringTable, tableTable := open(glua.OpenMath), open(glua.OpenString), open(glua.OpenTable)

	keepOnly(base, baseNames)
	keepOnly(mathTable, mathNames)
	keepOnly(stringTable, stringNames)
	keepOnly(tableTable, tableNames)
	l.SetGlobal("math", mathTable)
	l.SetGlobal("string", stringTable)
	l.SetGlobal("table", tableTable)

	// our own versions of the functions that need the meter
	stringTable.RawSetString("__index", stringTable) // for text:upper()
	l.SetFuncs(stringTable, map[string]glua.LGFunction{
		"upper":   s.changeText(strings.ToUpper),
		"lower":   s.changeText(strings.ToLower),
		"reverse": s.changeText(reverse),
		"rep":     s.repeat,
		"format":  s.format,
		"find":    s.find,
		"match":   s.match,
		"gmatch":  s.gmatch,
		"gsub":    s.gsub,
	})
	l.SetFuncs(tableTable, map[string]glua.LGFunction{
		"insert": s.insert,
		"concat": s.joinTable,
	})

	s.openGoValues()
	l.SetGlobal("safe", l.NewFunction(s.safe))
	l.SetGlobal(concatName, l.NewFunction(s.concat))
	l.SetGlobal(setName, l.NewFunction(s.set))
	l.SetGlobal(keyName, l.NewFunction(s.key))
	l.SetGlobal(tableName, l.NewFunction(s.countTable))
}

// keepOnly removes everything from a library table except these names.
func keepOnly(library *glua.LTable, names []string) {
	allowed := map[string]bool{}
	for _, name := range names {
		allowed[name] = true
	}
	var remove []glua.LValue
	library.ForEach(func(key, _ glua.LValue) {
		if !allowed[key.String()] {
			remove = append(remove, key)
		}
	})
	for _, key := range remove {
		library.RawSet(key, glua.LNil)
	}
}

// allocate counts memory, and stops the script when it is too much.
func (s *state) allocate(bytes int) {
	if err := s.meter.allocate(bytes); err != nil {
		s.lua.RaiseError("%v", err)
	}
}

// step counts work that is done in Go, where Lua does not count it.
func (s *state) step() {
	if err := s.meter.step(); err != nil {
		s.lua.RaiseError("%v", err)
	}
}

// newText counts the memory of a new text.
func (s *state) newText(text string) glua.LString {
	s.allocate(len(text))
	return glua.LString(text)
}

// ----- The functions rewrite.go puts in scripts -----

// concat is a .. b .. c.
func (s *state) concat(l *glua.LState) int {
	parts := make([]string, l.GetTop())
	size := 0
	for i := range parts {
		part := l.Get(i + 1)
		if !glua.LVCanConvToString(part) {
			return s.concatOther(l)
		}
		parts[i] = glua.LVAsString(part)
		size += len(parts[i])
	}
	s.allocate(size)
	l.Push(glua.LString(strings.Join(parts, "")))
	return 1
}

// concatOther is concat when a value is not text or a number. A table can say
// what to do with a __concat function. Lua joins the last two first.
func (s *state) concatOther(l *glua.LState) int {
	result := l.Get(l.GetTop())
	for i := l.GetTop() - 1; i >= 1; i-- {
		left := l.Get(i)
		if glua.LVCanConvToString(left) && glua.LVCanConvToString(result) {
			leftText, rightText := glua.LVAsString(left), glua.LVAsString(result)
			s.allocate(len(leftText) + len(rightText))
			result = glua.LString(leftText + rightText)
			continue
		}
		join := l.GetMetaField(left, "__concat")
		if join == glua.LNil {
			join = l.GetMetaField(result, "__concat")
		}
		if join == glua.LNil {
			l.RaiseError("can't join a %s and a %s with ..", left.Type(), result.Type())
		}
		l.Push(join)
		l.Push(left)
		l.Push(result)
		l.Call(2, 1)
		result = l.Get(-1)
		l.Pop(1)
	}
	l.Push(result)
	return 1
}

// set is t[key] = value.
func (s *state) set(l *glua.LState) int {
	object, key := l.CheckAny(1), l.CheckAny(2)
	if table, isTable := object.(*glua.LTable); isTable {
		if err := s.allocateKey(table, key); err != nil {
			l.RaiseError("%v", err)
		}
	}
	l.SetTable(object, key, l.Get(3))
	return 0
}

// key is the key in {[key] = value}. The table is new, so it is empty.
func (s *state) key(l *glua.LState) int {
	if err := s.allocateKey(&glua.LTable{}, l.Get(1)); err != nil {
		l.RaiseError("%v", err)
	}
	return 1
}

// countTable is {...}.
func (s *state) countTable(*glua.LState) int {
	s.allocate(tableBytes)
	return 1
}

// ----- Functions for scripts -----

// safe marks text as HTML that needs no escaping: return safe("<b>" .. x .. "</b>").
func (s *state) safe(l *glua.LState) int {
	l.Push(&glua.LUserData{Value: escape.SafeString(l.CheckString(1)), Metatable: s.goValues})
	return 1
}

func (s *state) changeText(change func(string) string) glua.LGFunction {
	return func(l *glua.LState) int {
		text := l.CheckString(1)
		s.allocate(len(text)) // before the work, because that takes time too
		l.Push(glua.LString(change(text)))
		return 1
	}
}

func reverse(text string) string {
	bytes := []byte(text)
	for i, j := 0, len(bytes)-1; i < j; i, j = i+1, j-1 {
		bytes[i], bytes[j] = bytes[j], bytes[i]
	}
	return string(bytes)
}

func (s *state) repeat(l *glua.LState) int {
	text, count := l.CheckString(1), float64(l.CheckNumber(2))
	if count < 1 || text == "" {
		l.Push(glua.LString(""))
		return 1
	}
	if size := float64(len(text)) * count; size < float64(s.meter.options.MaxMemoryBytes) {
		s.allocate(len(text) * int(count))
		l.Push(glua.LString(strings.Repeat(text, int(count))))
		return 1
	}
	s.allocate(-1) // more than there can ever be
	return 0
}

// formatCode is one code in string.format, like %5.2f. Lua allows at most two
// digits for the width. Without a limit, "%999999999d" would use 1 GB.
var formatCode = regexp.MustCompile(`^%[-+ #0]*[0-9]{0,2}(\.[0-9]{0,2})?[a-zA-Z]`)

func (s *state) format(l *glua.LState) int {
	format := l.CheckString(1)
	var result strings.Builder
	add := func(text string) {
		s.allocate(len(text))
		result.WriteString(text)
	}

	next := 1 // the argument used last
	for {
		text, _, found := strings.Cut(format, "%")
		add(text)
		if !found {
			break
		}
		format = format[len(text):]
		if strings.HasPrefix(format, "%%") {
			add("%")
			format = format[2:]
			continue
		}
		code := formatCode.FindString(format)
		if code == "" {
			l.RaiseError("invalid code in string.format, near %q", format[:min(len(format), 10)])
		}
		format = format[len(code):]
		next++

		letter := code[len(code)-1]
		switch letter {
		case 'd', 'i':
			add(fmt.Sprintf(code[:len(code)-1]+"d", int64(l.CheckNumber(next))))
		case 'c':
			add(string([]byte{byte(l.CheckInt(next))}))
		case 'o', 'x', 'X', 'u':
			if letter == 'u' {
				code = code[:len(code)-1] + "d"
			}
			add(fmt.Sprintf(code, uint64(int64(l.CheckNumber(next)))))
		case 'e', 'E', 'f', 'g', 'G':
			add(fmt.Sprintf(code, float64(l.CheckNumber(next))))
		case 's':
			add(fmt.Sprintf(code, l.ToStringMeta(l.CheckAny(next)).String()))
		case 'q':
			add(quoted(l.CheckString(next)))
		default:
			l.RaiseError("invalid code %q in string.format", code)
		}
	}
	l.Push(glua.LString(result.String()))
	return 1
}

// quoted writes text the way Lua code does.
func quoted(text string) string {
	return `"` + strings.NewReplacer(`"`, `\"`, `\`, `\\`, "\n", "\\\n", "\r", `\r`, "\x00", `\000`).Replace(text) + `"`
}

// insert is table.insert(t, value) and table.insert(t, position, value).
func (s *state) insert(l *glua.LState) int {
	table := l.CheckTable(1)
	switch l.GetTop() {
	case 2:
		s.allocate(itemBytes)
		table.Append(l.Get(2))
	case 3:
		position, size := l.CheckInt(2), table.Len()
		if position < 1 || position > size+1 {
			l.RaiseError("position %d is outside the table", position)
		}
		s.allocate(itemBytes)
		table.Insert(position, l.Get(3))
	default:
		l.RaiseError("table.insert needs a table and a value, or a table, a position and a value")
	}
	return 0
}

// joinTable is table.concat(t, separator, first, last).
func (s *state) joinTable(l *glua.LState) int {
	table, separator := l.CheckTable(1), l.OptString(2, "")
	first, last := l.OptInt(3, 1), l.OptInt(4, table.Len())
	var result strings.Builder
	for i := first; i <= last; i++ {
		s.step()
		item := table.RawGetInt(i)
		if !glua.LVCanConvToString(item) {
			l.RaiseError("can't join a %s, at position %d of the table", item.Type(), i)
		}
		text := glua.LVAsString(item)
		if i < last {
			text += separator
		}
		s.allocate(len(text))
		result.WriteString(text)
	}
	l.Push(glua.LString(result.String()))
	return 1
}
