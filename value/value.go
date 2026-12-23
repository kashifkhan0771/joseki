// Package value holds the rules for working with Go values inside templates:
// what counts as true, how a value is shown as text, how numbers mix,
// and how to compare two values.
//
// The render and filters packages both use these rules,
// so templates behave the same everywhere.
package value

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/kashifkhan0771/joseki/escape"
)

// Undefined stands for a value that is missing, like a variable nobody set.
// It shows as empty text and counts as false.
// Name is the missing name, to help with error messages.
type Undefined struct {
	Name string
}

// IsUndefined says if v is missing.
func IsUndefined(v any) bool {
	_, missing := v.(Undefined)
	return missing
}

// IsTrue says if a value counts as true in an "if".
// False values: nil, missing values, false, zero numbers,
// and empty strings, lists and maps. Everything else is true.
func IsTrue(v any) bool {
	if v == nil || IsUndefined(v) {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array, reflect.Chan:
		return rv.Len() > 0
	case reflect.Pointer, reflect.Interface, reflect.Func:
		return !rv.IsNil()
	}
	return true
}

// ToString shows a value as text, the way {{ value }} prints it.
// nil and missing values show as empty text.
func ToString(v any) string {
	switch v := v.(type) {
	case nil, Undefined:
		return ""
	case string:
		return v
	case fmt.Stringer, error:
		return fmt.Sprint(v)
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(rv.Bool())
	case reflect.Float32, reflect.Float64:
		return formatFloat(rv.Float())
	case reflect.String:
		return rv.String()
	}
	return fmt.Sprint(v)
}

// IsSafe says if v is text marked as HTML that is safe to print as it is.
func IsSafe(v any) bool {
	_, safe := v.(escape.SafeString)
	return safe
}

// Escape shows a value as HTML text. Safe text is not escaped again.
func Escape(v any) escape.SafeString {
	if safe, ok := v.(escape.SafeString); ok {
		return safe
	}
	return escape.HTML(ToString(v))
}

// formatFloat writes a float the way Jinja does:
// a whole number keeps ".0" (3.0), very big or very small numbers use e (1e+16).
func formatFloat(number float64) string {
	switch {
	case math.IsNaN(number):
		return "nan"
	case math.IsInf(number, 1):
		return "inf"
	case math.IsInf(number, -1):
		return "-inf"
	}

	size := math.Abs(number)
	if size >= 1e16 || (size != 0 && size < 1e-4) {
		return strconv.FormatFloat(number, 'e', -1, 64)
	}
	text := strconv.FormatFloat(number, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

// IsList is true for Go slices and arrays, but not strings or maps.
func IsList(v any) bool {
	if v == nil {
		return false
	}
	kind := reflect.ValueOf(v).Kind()
	return kind == reflect.Slice || kind == reflect.Array
}

// Integer returns v as an int64 if it is any whole-number Go type.
// Floats and bools don't count.
func Integer(v any) (int64, bool) {
	if v == nil {
		return 0, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if rv.Uint() <= math.MaxInt64 {
			return int64(rv.Uint()), true
		}
	}
	return 0, false
}

// Float returns v as a float64 if it is any number type, whole or not.
// Bools don't count.
func Float(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}

// String returns v as a string if it is any string type.
// It does not turn other values into text; use ToString for that.
func String(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.String {
		return rv.String(), true
	}
	return "", false
}

// Time returns v as a time if it is a Go time or a pointer to one.
func Time(v any) (time.Time, bool) {
	switch v := v.(type) {
	case time.Time:
		return v, true
	case *time.Time:
		if v != nil {
			return *v, true
		}
	}
	return time.Time{}, false
}

// TypeName gives a short, friendly name for the kind of value, for error messages.
func TypeName(v any) string {
	if v == nil {
		return "none"
	}
	if IsUndefined(v) {
		return "undefined"
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.String:
		return "string"
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.Map:
		return "map"
	case reflect.Func:
		return "function"
	}
	return fmt.Sprintf("%T", v)
}

// Equal says if two values are the same, for == and "in".
// Numbers are equal by value, so 1 == 1.0. Strings of any string type compare as text.
func Equal(a, b any) bool {
	// two missing values are equal, but missing is not equal to none
	if IsUndefined(a) || IsUndefined(b) {
		return IsUndefined(a) && IsUndefined(b)
	}
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	// whole numbers compare as whole numbers, so big ones stay exact
	if aInteger, ok := Integer(a); ok {
		if bInteger, ok := Integer(b); ok {
			return aInteger == bInteger
		}
	}
	if aNumber, ok := Float(a); ok {
		if bNumber, ok := Float(b); ok {
			return aNumber == bNumber
		}
	}
	if aText, ok := String(a); ok {
		if bText, ok := String(b); ok {
			return aText == bText
		}
	}
	// the same moment can be written in two time zones
	if aTime, ok := Time(a); ok {
		if bTime, ok := Time(b); ok {
			return aTime.Equal(bTime)
		}
	}

	// lists are equal when all their items are, even if their Go types
	// differ, so the template list [1, 2] equals a Go []int{1, 2}
	if IsList(a) && IsList(b) {
		aItems, _ := List(a)
		bItems, _ := List(b)
		if len(aItems) != len(bItems) {
			return false
		}
		for i := range aItems {
			if !Equal(aItems[i], bItems[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

// Compare orders two values, for <, >, <= and >= and for sorting.
// It returns -1 when a comes first, 1 when b comes first, and 0 when they are equal.
// Only two numbers, two strings or two times can be compared.
func Compare(a, b any) (int, error) {
	if aInteger, ok := Integer(a); ok {
		if bInteger, ok := Integer(b); ok {
			return compareOrdered(aInteger, bInteger), nil
		}
	}
	if aNumber, ok := Float(a); ok {
		if bNumber, ok := Float(b); ok {
			return compareOrdered(aNumber, bNumber), nil
		}
	}
	if aText, ok := String(a); ok {
		if bText, ok := String(b); ok {
			return strings.Compare(aText, bText), nil
		}
	}
	if aTime, ok := Time(a); ok {
		if bTime, ok := Time(b); ok {
			return aTime.Compare(bTime), nil
		}
	}
	return 0, fmt.Errorf("can't compare %s and %s", TypeName(a), TypeName(b))
}

func compareOrdered[T int64 | float64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
