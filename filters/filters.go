// Package filters holds the built-in filters, like upper and round,
// and the built-in tests, like defined and even.
//
// A filter changes a value: {{ name | upper }}.
// A test checks a value: {% if count is even %}.
package filters

import (
	"fmt"
	"reflect"

	"github.com/kashifkhan0771/joseki/value"
)

// Filter changes the input value, using the arguments given in the template.
type Filter func(input any, arguments value.Arguments) (any, error)

// Test checks the input value and says true or false.
type Test func(input any, arguments value.Arguments) (bool, error)

// Builtin returns a new map holding all built-in filters.
// Each call gives a fresh map, so changing it does not change anyone else's.
func Builtin() map[string]Filter {
	return map[string]Filter{
		"date":      date,
		"default":   defaultFilter,
		"d":         defaultFilter,
		"e":         escapeFilter,
		"escape":    escapeFilter,
		"first":     first,
		"float":     toFloat,
		"int":       toInteger,
		"join":      join,
		"last":      last,
		"length":    length,
		"list":      list,
		"lower":     lower,
		"replace":   replace,
		"reverse":   reverse,
		"round":     round,
		"safe":      safe,
		"sort":      sortFilter,
		"string":    toString,
		"title":     title,
		"trim":      trim,
		"truncate":  truncate,
		"upper":     upper,
		"urlencode": urlencode,
	}
}

// BuiltinTests returns a new map holding all built-in tests.
func BuiltinTests() map[string]Test {
	return map[string]Test{
		"boolean":     isBoolean,
		"defined":     isDefined,
		"divisibleby": isDivisibleBy,
		"even":        isEven,
		"false":       isFalse,
		"float":       isFloat,
		"integer":     isInteger,
		"iterable":    isIterable,
		"lower":       isLower,
		"mapping":     isMapping,
		"none":        isNone,
		"number":      isNumber,
		"odd":         isOdd,
		"sequence":    isSequence,
		"string":      isString,
		"true":        isTrue,
		"undefined":   isUndefined,
		"upper":       isUpper,
	}
}

// MakeFilter turns a plain Go function into a filter.
// The input value is passed as the first argument, and the
// template's arguments follow: {{ x | f(1, 2) }} calls f(x, 1, 2).
// The function must return one value, or a value and an error.
func MakeFilter(function any) (Filter, error) {
	if filter, ok := function.(Filter); ok {
		return filter, nil
	}
	if filter, ok := function.(func(any, value.Arguments) (any, error)); ok {
		return filter, nil
	}

	goFunction, err := checkFunction(function)
	if err != nil {
		return nil, err
	}
	return func(input any, arguments value.Arguments) (any, error) {
		if len(arguments.Named) > 0 {
			return nil, fmt.Errorf("named arguments only work with built-in filters")
		}
		return value.Call(goFunction, append([]any{input}, arguments.Positional...))
	}, nil
}

// MakeTest turns a plain Go function into a test.
// It works like MakeFilter, but the function must return a bool.
func MakeTest(function any) (Test, error) {
	if test, ok := function.(Test); ok {
		return test, nil
	}
	if test, ok := function.(func(any, value.Arguments) (bool, error)); ok {
		return test, nil
	}

	goFunction, err := checkFunction(function)
	if err != nil {
		return nil, err
	}
	if goFunction.Type().Out(0).Kind() != reflect.Bool {
		return nil, fmt.Errorf("a test function must return a bool")
	}
	return func(input any, arguments value.Arguments) (bool, error) {
		if len(arguments.Named) > 0 {
			return false, fmt.Errorf("named arguments only work with built-in tests")
		}
		result, err := value.Call(goFunction, append([]any{input}, arguments.Positional...))
		if err != nil {
			return false, err
		}
		return reflect.ValueOf(result).Bool(), nil
	}, nil
}

// checkFunction makes sure the value is a function that takes the input value
// and returns one value, or a value and an error.
func checkFunction(function any) (reflect.Value, error) {
	goFunction := reflect.ValueOf(function)
	if goFunction.Kind() != reflect.Func || goFunction.IsNil() {
		return reflect.Value{}, fmt.Errorf("expected a function, got %T", function)
	}
	if goFunction.Type().NumIn() == 0 {
		return reflect.Value{}, fmt.Errorf("the function must take at least one argument, the input value")
	}
	if err := value.CheckResults(goFunction.Type()); err != nil {
		return reflect.Value{}, err
	}
	return goFunction, nil
}

// ----- Helpers for reading filter arguments -----
// An argument that was not given is Undefined, so these fall back to a default.

func integerArgument(argument any, name string, fallback int64) (int64, error) {
	if value.IsUndefined(argument) {
		return fallback, nil
	}
	number, ok := value.Integer(argument)
	if !ok {
		return 0, fmt.Errorf("%s must be a whole number, got %s", name, value.TypeName(argument))
	}
	return number, nil
}

func stringArgument(argument any, fallback string) string {
	if value.IsUndefined(argument) {
		return fallback
	}
	return value.ToString(argument)
}

func boolArgument(argument any, fallback bool) bool {
	if value.IsUndefined(argument) {
		return fallback
	}
	return value.IsTrue(argument)
}
