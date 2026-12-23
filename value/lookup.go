package value

import (
	"fmt"
	"iter"
	"reflect"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/limits"
)

// Attribute gets object.name.
//
// For maps it reads the key "name".
// For structs it looks for, in this order:
//  1. an exported field with the tag joseki:"name"
//  2. a field or method called exactly "name"
//  3. a field or method called "Name" (first letter made upper case)
//  4. a field or method called "NAME" (all upper case, for names like URL and ID)
//
// Methods with no arguments are called, and their result is returned.
// Methods that take arguments are returned as functions, so they can be called later.
// When nothing is found, the result is Undefined.
// When the sandbox does not allow methods, finding one is an error.
func Attribute(object any, name string, sandbox *limits.Sandbox) (any, error) {
	original := reflect.ValueOf(object)
	inner, ok := unwrap(original)
	if !ok {
		return Undefined{Name: name}, nil
	}

	switch inner.Kind() {
	case reflect.Map:
		return mapValue(inner, name), nil
	case reflect.Struct:
		return structValue(original, inner, name, sandbox)
	}

	// other types can still have methods, like a named slice type
	for candidate := range nameCandidates(name) {
		if method, found := findMethod(original, candidate); found {
			return useMethod(method, candidate, sandbox)
		}
	}
	return Undefined{Name: name}, nil
}

func structValue(original, inner reflect.Value, name string, sandbox *limits.Sandbox) (any, error) {
	fields := fieldsOf(inner.Type())

	// 1. a field with the tag joseki:"name"
	if field, found := fields.byTag[name]; found {
		return fieldValue(inner, field), nil
	}

	// 2. to 4. the name as written, then with upper case letters
	for candidate := range nameCandidates(name) {
		if field, found := fields.byName[candidate]; found {
			return fieldValue(inner, field), nil
		}
		if method, found := findMethod(original, candidate); found {
			return useMethod(method, candidate, sandbox)
		}
	}
	return Undefined{Name: name}, nil
}

// structFields holds the exported fields of a struct type.
type structFields struct {
	byTag  map[string]reflect.StructField // by the name in a joseki:"name" tag
	byName map[string]reflect.StructField // by the name in Go
}

// fieldCache keeps the structFields of each type. Finding them again for every
// {{ user.name }} was a large part of the time a render took.
// It holds only types of the program, so a template can't make it grow.
var fieldCache sync.Map // reflect.Type to *structFields

func fieldsOf(structType reflect.Type) *structFields {
	if cached, found := fieldCache.Load(structType); found {
		return cached.(*structFields)
	}
	fields := &structFields{byTag: map[string]reflect.StructField{}, byName: map[string]reflect.StructField{}}
	for _, field := range reflect.VisibleFields(structType) {
		if !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("joseki")
		if _, taken := fields.byTag[tag]; tag != "" && !taken {
			fields.byTag[tag] = field
		}
		// a name that two embedded structs share can't be used, the same as in Go
		if field, found := structType.FieldByName(field.Name); found && field.IsExported() {
			fields.byName[field.Name] = field
		}
	}
	fieldCache.Store(structType, fields)
	return fields
}

// fieldValue reads a struct field.
// A field inside a nil embedded pointer gives Undefined instead of a crash.
func fieldValue(inner reflect.Value, field reflect.StructField) any {
	found, err := inner.FieldByIndexErr(field.Index)
	if err != nil {
		return Undefined{Name: field.Name}
	}
	return found.Interface()
}

// useMethod calls a method that takes no arguments.
// A method that needs arguments is returned as a function instead.
func useMethod(method reflect.Value, name string, sandbox *limits.Sandbox) (any, error) {
	if err := sandbox.CheckMethod(name); err != nil {
		return nil, err
	}
	if method.Type().NumIn() == 0 {
		return Call(method, nil)
	}
	return method.Interface(), nil
}

// Method finds a method by name, with the same upper case rules as Attribute.
// It is used for calls with arguments, like user.greet("hi").
func Method(object any, name string) (reflect.Value, bool) {
	original := reflect.ValueOf(object)
	if !original.IsValid() || IsUndefined(object) {
		return reflect.Value{}, false
	}
	for candidate := range nameCandidates(name) {
		if method, found := findMethod(original, candidate); found {
			return method, true
		}
	}
	return reflect.Value{}, false
}

// findMethod looks for an exported method.
// Methods with a pointer receiver need a pointer, so for a plain value
// we make a pointer to a copy of it.
func findMethod(original reflect.Value, name string) (reflect.Value, bool) {
	method := original.MethodByName(name)
	if method.IsValid() {
		return method, true
	}
	if original.Kind() != reflect.Pointer && original.Kind() != reflect.Interface {
		pointer := reflect.New(original.Type())
		pointer.Elem().Set(original)
		method = pointer.MethodByName(name)
		if method.IsValid() {
			return method, true
		}
	}
	return reflect.Value{}, false
}

// nameCandidates gives the Go names to look for, in order: the name as
// written, with its first letter upper case, and all in upper case.
// So "name" finds Name, and "url" finds URL.
// Each one is made only when the ones before it were not found.
func nameCandidates(name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !yield(name) {
			return
		}
		first, size := utf8.DecodeRuneInString(name)
		capitalized := string(unicode.ToUpper(first)) + name[size:]
		if capitalized != name && !yield(capitalized) {
			return
		}
		if upper := strings.ToUpper(name); upper != name && upper != capitalized {
			yield(upper)
		}
	}
}

// Index gets object[key].
// Lists and strings take a whole number; a negative one counts from the end.
// Maps take a key of their key type. A string key on a struct works like Attribute.
// Anything not found is Undefined.
func Index(object, key any, sandbox *limits.Sandbox) (any, error) {
	inner, ok := unwrap(reflect.ValueOf(object))
	if !ok {
		return Undefined{Name: ToString(key)}, nil
	}

	switch inner.Kind() {
	case reflect.Slice, reflect.Array, reflect.String:
		position, isInteger := Integer(key)
		if !isInteger {
			break
		}
		if inner.Kind() == reflect.String {
			characters := []rune(inner.String())
			if position < 0 {
				position += int64(len(characters))
			}
			if position < 0 || position >= int64(len(characters)) {
				return Undefined{Name: ToString(key)}, nil
			}
			return string(characters[position]), nil
		}
		if position < 0 {
			position += int64(inner.Len())
		}
		if position < 0 || position >= int64(inner.Len()) {
			return Undefined{Name: ToString(key)}, nil
		}
		return inner.Index(int(position)).Interface(), nil

	case reflect.Map:
		mapKey, ok := convertKey(key, inner.Type().Key())
		if !ok {
			return Undefined{Name: ToString(key)}, nil
		}
		found := inner.MapIndex(mapKey)
		if !found.IsValid() {
			return Undefined{Name: ToString(key)}, nil
		}
		return found.Interface(), nil
	}

	// a string key works like an attribute: user["name"] is user.name
	if name, isString := String(key); isString {
		return Attribute(object, name, sandbox)
	}
	return Undefined{Name: ToString(key)}, nil
}

// Slice gets object[start:stop] from a list or string.
// start and stop can be nil to mean "from the start" or "to the end",
// and can be negative to count from the end. Out of range values are cut to fit.
func Slice(object, start, stop any) (any, error) {
	if object == nil || IsUndefined(object) {
		return Undefined{}, nil
	}

	// strings are cut by characters, lists by items
	if text, isString := String(object); isString {
		characters := []rune(text)
		from, to, err := sliceRange(start, stop, len(characters))
		if err != nil {
			return nil, err
		}
		return string(characters[from:to]), nil
	}

	items, ok := List(object)
	if !ok {
		return nil, fmt.Errorf("can't slice %s", TypeName(object))
	}
	from, to, err := sliceRange(start, stop, len(items))
	if err != nil {
		return nil, err
	}
	return append([]any{}, items[from:to]...), nil
}

// sliceRange turns start and stop into real positions between 0 and length.
func sliceRange(start, stop any, length int) (from, to int, err error) {
	from, err = sliceBound(start, 0, length)
	if err != nil {
		return 0, 0, err
	}
	to, err = sliceBound(stop, length, length)
	if err != nil {
		return 0, 0, err
	}
	return from, max(from, to), nil
}

// sliceBound turns one side of a slice into a real position.
func sliceBound(bound any, fallback, length int) (int, error) {
	if bound == nil || IsUndefined(bound) {
		return fallback, nil
	}
	position, ok := Integer(bound)
	if !ok {
		return 0, fmt.Errorf("slice positions must be whole numbers, got %s", TypeName(bound))
	}
	if position < 0 {
		position += int64(length)
	}
	return int(min(max(position, 0), int64(length))), nil
}

// Length returns how many items a list or map has, or how many characters a string has.
// Missing values and nil have length 0.
func Length(v any) (int, bool) {
	inner, ok := unwrap(reflect.ValueOf(v))
	if !ok {
		return 0, true
	}
	switch inner.Kind() {
	case reflect.String:
		return utf8.RuneCountInString(inner.String()), true
	case reflect.Slice, reflect.Array, reflect.Map:
		return inner.Len(), true
	}
	return 0, false
}

// List returns the items of a value, for loops and list filters:
// a list gives its items, a map gives its keys in sorted order,
// and a string gives its characters. Missing values and nil give no items.
func List(v any) ([]any, bool) {
	inner, ok := unwrap(reflect.ValueOf(v))
	if !ok {
		return nil, true
	}

	switch inner.Kind() {
	case reflect.Slice, reflect.Array:
		items := make([]any, inner.Len())
		for i := range items {
			items[i] = inner.Index(i).Interface()
		}
		return items, true
	case reflect.Map:
		keys, _ := mapItems(inner)
		return keys, true
	case reflect.String:
		var items []any
		for _, character := range inner.String() {
			items = append(items, string(character))
		}
		return items, true
	}
	return nil, false
}

// MapItems returns the keys and values of a map, with keys in sorted order.
// ok is false when v is not a map.
func MapItems(v any) (keys, values []any, ok bool) {
	inner, isValid := unwrap(reflect.ValueOf(v))
	if !isValid || inner.Kind() != reflect.Map {
		return nil, nil, false
	}
	keys, values = mapItems(inner)
	return keys, values, true
}

// mapItems reads a map's keys and values. Go maps have no order,
// so keys are sorted to make the output the same every time.
func mapItems(m reflect.Value) (keys, values []any) {
	mapKeys := m.MapKeys()
	sort.Slice(mapKeys, func(i, j int) bool {
		a, b := mapKeys[i].Interface(), mapKeys[j].Interface()
		order, err := Compare(a, b)
		if err != nil {
			// keys that can't be compared, like structs, are sorted by their text
			return fmt.Sprint(a) < fmt.Sprint(b)
		}
		return order < 0
	})
	for _, key := range mapKeys {
		keys = append(keys, key.Interface())
		values = append(values, m.MapIndex(key).Interface())
	}
	return keys, values
}

// Contains checks "item in container":
// text inside a string, an item in a list, or a key in a map.
func Contains(container, item any) (bool, error) {
	if container == nil || IsUndefined(container) {
		return false, nil
	}

	if text, ok := String(container); ok {
		part, ok := String(item)
		if !ok {
			return false, fmt.Errorf("can't look for %s inside a string", TypeName(item))
		}
		return strings.Contains(text, part), nil
	}

	inner, _ := unwrap(reflect.ValueOf(container))
	switch inner.Kind() {
	case reflect.Map:
		key, ok := convertKey(item, inner.Type().Key())
		return ok && inner.MapIndex(key).IsValid(), nil
	case reflect.Slice, reflect.Array:
		for i := 0; i < inner.Len(); i++ {
			if Equal(inner.Index(i).Interface(), item) {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("can't use \"in\" with %s", TypeName(container))
}

// convertKey turns a template value into a map key of the given type.
// For example the template number 1 (an int64) becomes an int key.
func convertKey(key any, keyType reflect.Type) (reflect.Value, bool) {
	if key == nil || IsUndefined(key) {
		return reflect.Value{}, false
	}
	// in a map[any]any, text from a macro should find the same key as plain text
	if safe, ok := key.(escape.SafeString); ok && keyType != safeStringType {
		key = string(safe)
	}
	// a key that can't be compared, like a list, can't be in a map,
	// and Go panics if we try to look it up
	keyValue := reflect.ValueOf(key)
	if !keyValue.Comparable() {
		return reflect.Value{}, false
	}
	switch {
	case keyValue.Type().AssignableTo(keyType):
		return keyValue, true
	case isNumberKind(keyValue.Kind()) && isNumberKind(keyType.Kind()):
		return keyValue.Convert(keyType), true
	case keyValue.Kind() == reflect.String && keyType.Kind() == reflect.String:
		return keyValue.Convert(keyType), true
	}
	return reflect.Value{}, false
}

// mapValue reads a map key by name. The map's key type must be a string type,
// or any (interface), for this to find something.
func mapValue(m reflect.Value, name string) any {
	key, ok := convertKey(name, m.Type().Key())
	if !ok {
		return Undefined{Name: name}
	}
	found := m.MapIndex(key)
	if !found.IsValid() {
		return Undefined{Name: name}
	}
	return found.Interface()
}

// unwrap follows pointers and interfaces to the value inside.
// ok is false for nil, missing values, and nil pointers.
func unwrap(v reflect.Value) (reflect.Value, bool) {
	if !v.IsValid() {
		return v, false
	}
	if v.Type() == reflect.TypeFor[Undefined]() {
		return v, false
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return v, false
		}
		v = v.Elem()
	}
	return v, true
}

func isNumberKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}
