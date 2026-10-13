package filters

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/kashifkhan0771/joseki/value"
)

// Built-in tests, used like {% if x is defined %}.

func isDefined(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	return !value.IsUndefined(input), err
}

func isUndefined(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	return value.IsUndefined(input), err
}

// isNone is true for nil, and for nil pointers from Go data.
func isNone(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	if input == nil {
		return true, err
	}
	inner := reflect.ValueOf(input)
	return inner.Kind() == reflect.Pointer && inner.IsNil(), err
}

func isBoolean(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	return kindOf(input) == reflect.Bool, err
}

func isTrue(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	flag, ok := input.(bool)
	return ok && flag, err
}

func isFalse(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	flag, ok := input.(bool)
	return ok && !flag, err
}

func isNumber(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	_, ok := value.Float(input)
	return ok, err
}

func isInteger(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	_, ok := value.Integer(input)
	return ok, err
}

func isFloat(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	kind := kindOf(input)
	return kind == reflect.Float32 || kind == reflect.Float64, err
}

func isString(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	_, ok := value.String(input)
	return ok, err
}

func isMapping(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	return kindOf(input) == reflect.Map, err
}

// isIterable is true for anything a for loop can go over.
func isIterable(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	if input == nil || value.IsUndefined(input) {
		return false, err
	}
	_, ok := value.List(input)
	return ok, err
}

// isSequence is true for lists and strings.
func isSequence(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	kind := kindOf(input)
	return kind == reflect.Slice || kind == reflect.Array || kind == reflect.String, err
}

func isEven(input any, arguments value.Arguments) (bool, error) {
	return isDivisible(input, arguments, "even", 2)
}

func isOdd(input any, arguments value.Arguments) (bool, error) {
	even, err := isDivisible(input, arguments, "odd", 2)
	return !even && err == nil, err
}

// isDivisibleBy checks x is divisibleby(3).
func isDivisibleBy(input any, arguments value.Arguments) (bool, error) {
	values, err := arguments.Bind("number")
	if err != nil {
		return false, err
	}
	divisor, ok := value.Integer(values[0])
	if !ok {
		return false, fmt.Errorf("divisibleby needs a whole number, got %s", value.TypeName(values[0]))
	}
	return isDivisible(input, value.Arguments{}, "divisibleby", divisor)
}

func isDivisible(input any, arguments value.Arguments, testName string, divisor int64) (bool, error) {
	if _, err := arguments.Bind(); err != nil {
		return false, err
	}
	if divisor == 0 {
		return false, fmt.Errorf("can't divide by zero")
	}
	number, ok := value.Integer(input)
	if !ok {
		return false, fmt.Errorf("%s needs a whole number, got %s", testName, value.TypeName(input))
	}
	return number%divisor == 0, nil
}

func isLower(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	text, ok := value.String(input)
	return ok && strings.ToLower(text) == text, err
}

func isUpper(input any, arguments value.Arguments) (bool, error) {
	_, err := arguments.Bind()
	text, ok := value.String(input)
	return ok && strings.ToUpper(text) == text, err
}

// kindOf gives the Go kind of a value, looking through pointers.
func kindOf(input any) reflect.Kind {
	inner := reflect.ValueOf(input)
	for inner.Kind() == reflect.Pointer && !inner.IsNil() {
		inner = inner.Elem()
	}
	return inner.Kind()
}
