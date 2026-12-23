package lua

import (
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/kashifkhan0771/joseki/limits"
	"github.com/kashifkhan0771/joseki/value"
	glua "github.com/yuin/gopher-lua"
)

// How values change between Go and Lua:
//
//	nil, missing values      nil
//	bool, numbers, strings   the same
//	lists and maps           a table, as a copy
//	other Go values          kept as they are; scripts can read their fields
//
// Lua has one kind of number. Coming back, a whole one is an int64.
// A table with the keys 1, 2, 3... comes back as a list, also an empty one,
// and any other table as a map with text keys.

// maxValueDepth is how deep lists and maps can be inside each other.
// It also stops a table that is inside itself.
const maxValueDepth = 100

var errTooDeep = fmt.Errorf("lists or tables are more than %d levels inside each other", maxValueDepth)

// maxExact is the biggest whole number a float64 holds exactly.
const maxExact = 1 << 53

// Rough sizes in memory, for the meter.
const (
	itemBytes  = 64   // one value in a table
	tableBytes = 2048 // a table with a few names in it
)

// toLua turns a Go value into a Lua one.
func (s *state) toLua(v any, depth int) (glua.LValue, error) {
	if depth > maxValueDepth {
		return nil, errTooDeep
	}
	if err := s.meter.allocate(itemBytes); err != nil {
		return nil, err
	}
	if v == nil || value.IsUndefined(v) {
		return glua.LNil, nil
	}
	if text, ok := value.String(v); ok {
		return glua.LString(text), nil
	}
	if number, ok := value.Float(v); ok {
		return glua.LNumber(number), nil
	}
	if kind := reflect.ValueOf(v); kind.Kind() == reflect.Bool {
		return glua.LBool(kind.Bool()), nil
	}

	if keys, items, ok := value.MapItems(v); ok {
		return s.newTable(keys, items, depth)
	}
	inner := reflect.ValueOf(v)
	for inner.Kind() == reflect.Pointer && !inner.IsNil() {
		inner = inner.Elem()
	}
	switch inner.Kind() {
	case reflect.Pointer: // a nil one
		return glua.LNil, nil
	case reflect.Slice, reflect.Array:
		items, _ := value.List(v)
		return s.newTable(nil, items, depth)
	}
	return &glua.LUserData{Value: v, Metatable: s.goValues}, nil
}

// newTable makes a table. Without keys, the items get the keys 1, 2, 3...
func (s *state) newTable(keys, items []any, depth int) (glua.LValue, error) {
	if err := s.meter.allocate(tableBytes); err != nil {
		return nil, err
	}
	table := s.lua.NewTable()
	for i, item := range items {
		converted, err := s.toLua(item, depth+1)
		if err != nil {
			return nil, err
		}
		var key glua.LValue = glua.LNumber(i + 1)
		if keys != nil {
			if number, isNumber := value.Float(keys[i]); isNumber {
				key = glua.LNumber(number)
			} else {
				key = glua.LString(value.ToString(keys[i]))
			}
		}
		if err := s.allocateKey(table, key); err != nil {
			return nil, err
		}
		table.RawSet(key, converted)
	}
	return table, nil
}

// allocateKey counts the memory for writing to table[key]. The numbers from 1
// up live in an array, and Lua fills it up to the key.
func (s *state) allocateKey(table *glua.LTable, key glua.LValue) error {
	bytes := itemBytes
	if number, ok := key.(glua.LNumber); ok && number >= 1 && number < glua.LNumber(glua.MaxArrayIndex) {
		if size := table.Len(); int(number) > size {
			bytes += (int(number) - size) * 16
		}
	}
	return s.meter.allocate(bytes)
}

// toGo turns a Lua value into a Go one.
func (s *state) toGo(v glua.LValue, depth int) (any, error) {
	if depth > maxValueDepth {
		return nil, errTooDeep
	}
	if err := s.meter.allocate(itemBytes); err != nil {
		return nil, err
	}
	switch v := v.(type) {
	case *glua.LNilType:
		return nil, nil
	case glua.LBool:
		return bool(v), nil
	case glua.LString:
		return string(v), nil
	case glua.LNumber:
		number := float64(v)
		if number == math.Trunc(number) && math.Abs(number) <= maxExact {
			return int64(number), nil
		}
		return number, nil
	case *glua.LUserData:
		return v.Value, nil
	case *glua.LTable:
		return s.tableToGo(v, depth)
	}
	return nil, fmt.Errorf("can't use a Lua %s in a template", v.Type())
}

func (s *state) tableToGo(table *glua.LTable, depth int) (any, error) {
	size := table.Len()
	count := 0
	table.ForEach(func(_, _ glua.LValue) { count++ })

	// a list has only the keys 1 to size, with nothing missing
	isList := count == size
	for i := 1; i <= size && isList; i++ {
		isList = table.RawGetInt(i) != glua.LNil
	}
	if isList {
		items := make([]any, size)
		for i := range items {
			var err error
			if items[i], err = s.toGo(table.RawGetInt(i+1), depth+1); err != nil {
				return nil, err
			}
		}
		return items, nil
	}

	result := map[string]any{}
	var failed error
	table.ForEach(func(key, item glua.LValue) {
		if failed != nil {
			return
		}
		switch key.(type) {
		case glua.LString, glua.LNumber:
			result[key.String()], failed = s.toGo(item, depth+1)
		default:
			failed = fmt.Errorf("can't use a table with a %s as key in a template", key.Type())
		}
	})
	return result, failed
}

// openGoValues makes the metatable for Go values, so user.name works in Lua
// with the same rules as in a template.
func (s *state) openGoValues() {
	s.goValues = s.lua.NewTable()
	s.goValues.RawSetString("__metatable", glua.LFalse) // hides it from getmetatable
	s.goValues.RawSetString("__index", s.lua.NewFunction(func(l *glua.LState) int {
		object, name := l.CheckUserData(1), l.CheckString(2)
		found, err := value.Attribute(object.Value, name, &limits.Sandbox{AllowMethods: s.allowMethods})
		if err == nil && value.TypeName(found) == "function" {
			err = errors.New("can't use Go functions in Lua")
		}
		if err != nil {
			l.RaiseError("%s: %v", name, err)
		}
		converted, err := s.toLua(found, 0)
		if err != nil {
			l.RaiseError("%v", err)
		}
		l.Push(converted)
		return 1
	}))
	s.goValues.RawSetString("__tostring", s.lua.NewFunction(func(l *glua.LState) int {
		l.Push(s.newText(value.ToString(l.CheckUserData(1).Value)))
		return 1
	}))
}
