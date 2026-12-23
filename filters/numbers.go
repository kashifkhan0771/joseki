package filters

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kashifkhan0771/joseki/value"
)

// Filters that change the type of a value, or work on numbers.

// defaultFilter gives a fallback when the value is missing:
// {{ name | default("guest") }}. With true as the second argument,
// it also gives the fallback for empty or false values.
func defaultFilter(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("default_value", "boolean")
	if err != nil {
		return nil, err
	}
	useFallback := value.IsUndefined(input) || (boolArgument(values[1], false) && !value.IsTrue(input))
	if !useFallback {
		return input, nil
	}
	if value.IsUndefined(values[0]) {
		return "", nil
	}
	return values[0], nil
}

// round rounds a number to precision digits after the dot.
// method can be "common" (the normal way), "ceil" (always up) or "floor" (always down).
// The result is always a float, the same as Jinja.
func round(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("precision", "method")
	if err != nil {
		return nil, err
	}
	precision, err := integerArgument(values[0], "precision", 0)
	if err != nil {
		return nil, err
	}
	number, ok := value.Float(input)
	if !ok {
		return nil, fmt.Errorf("round needs a number, got %s", value.TypeName(input))
	}

	scale := math.Pow(10, float64(precision))
	switch method := stringArgument(values[1], "common"); method {
	case "common":
		return math.Round(number*scale) / scale, nil
	case "ceil":
		return math.Ceil(number*scale) / scale, nil
	case "floor":
		return math.Floor(number*scale) / scale, nil
	default:
		return nil, fmt.Errorf(`round method must be "common", "ceil" or "floor", got %q`, method)
	}
}

// toInteger turns a value into a whole number. Floats lose the part after the dot.
// Text is read as a number in the given base (10 by default).
// When that does not work, the default is returned (0 if not given).
func toInteger(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("default", "base")
	if err != nil {
		return nil, err
	}
	base, err := integerArgument(values[1], "base", 10)
	if err != nil {
		return nil, err
	}

	if number, ok := value.Integer(input); ok {
		return number, nil
	}
	if number, ok := value.Float(input); ok {
		return int64(number), nil
	}
	if flag, ok := input.(bool); ok {
		if flag {
			return int64(1), nil
		}
		return int64(0), nil
	}
	if text, ok := value.String(input); ok {
		text = strings.TrimSpace(text)
		if number, err := strconv.ParseInt(text, int(base), 64); err == nil {
			return number, nil
		}
		if number, err := strconv.ParseFloat(text, 64); err == nil && base == 10 {
			return int64(number), nil
		}
	}

	if value.IsUndefined(values[0]) {
		return int64(0), nil
	}
	return values[0], nil
}

// toFloat turns a value into a float.
// When that does not work, the default is returned (0.0 if not given).
func toFloat(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("default")
	if err != nil {
		return nil, err
	}
	if number, ok := value.Float(input); ok {
		return number, nil
	}
	if text, ok := value.String(input); ok {
		if number, err := strconv.ParseFloat(strings.TrimSpace(text), 64); err == nil {
			return number, nil
		}
	}
	if value.IsUndefined(values[0]) {
		return 0.0, nil
	}
	return values[0], nil
}

// toString shows a value as text. Safe HTML is already text, and stays safe.
func toString(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	if value.IsSafe(input) {
		return input, nil
	}
	return value.ToString(input), nil
}
