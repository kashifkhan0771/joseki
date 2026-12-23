package value

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/limits"
)

// Call calls a Go function with values from a template.
//
// Each value is changed to the type the function wants when that is safe:
// numbers to other number types, any value to a string, and
// nil or missing values to the zero value.
// The function must return one value, or a value and an error.
// If the function panics, the panic is turned into an error.
func Call(function reflect.Value, arguments []any) (result any, err error) {
	functionType := function.Type()
	if err := CheckResults(functionType); err != nil {
		return nil, err
	}

	// check the number of arguments; a "...args" function takes any number at the end
	fixedCount := functionType.NumIn()
	if functionType.IsVariadic() {
		fixedCount--
	}
	tooFew := len(arguments) < fixedCount
	tooMany := !functionType.IsVariadic() && len(arguments) > fixedCount
	if tooFew || tooMany {
		return nil, fmt.Errorf("function takes %d arguments, got %d", fixedCount, len(arguments))
	}

	// change each argument to the type the function wants
	inputs := make([]reflect.Value, len(arguments))
	for i, argument := range arguments {
		var wantedType reflect.Type
		if functionType.IsVariadic() && i >= fixedCount {
			wantedType = functionType.In(fixedCount).Elem()
		} else {
			wantedType = functionType.In(i)
		}
		inputs[i], err = convertArgument(argument, wantedType)
		if err != nil {
			return nil, fmt.Errorf("argument %d: %w", i+1, err)
		}
	}

	// a panic inside the function should not crash the whole program
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("function panicked: %v", recovered)
		}
	}()

	outputs := function.Call(inputs)
	if len(outputs) == 2 && !outputs[1].IsNil() {
		return nil, outputs[1].Interface().(error)
	}
	return outputs[0].Interface(), nil
}

var (
	errorType      = reflect.TypeFor[error]()
	safeStringType = reflect.TypeFor[escape.SafeString]()
)

// CheckResults checks that a function returns one value, or a value and an error.
func CheckResults(functionType reflect.Type) error {
	switch {
	case functionType.NumOut() == 1:
		return nil
	case functionType.NumOut() == 2 && functionType.Out(1) == errorType:
		return nil
	}
	return fmt.Errorf("function must return one value, or a value and an error")
}

// convertArgument changes a template value to the type a Go function wants.
func convertArgument(argument any, wantedType reflect.Type) (reflect.Value, error) {
	if argument == nil || IsUndefined(argument) {
		return reflect.Zero(wantedType), nil
	}

	given := reflect.ValueOf(argument)
	switch {
	case given.Type().AssignableTo(wantedType):
		return given, nil
	case isNumberKind(given.Kind()) && isNumberKind(wantedType.Kind()):
		return given.Convert(wantedType), nil
	case wantedType == safeStringType:
		// a plain conversion would mark any text as safe HTML
		return reflect.ValueOf(Escape(argument)), nil
	case wantedType.Kind() == reflect.String:
		return reflect.ValueOf(ToString(argument)).Convert(wantedType), nil
	}
	return reflect.Value{}, fmt.Errorf("can't use %s as %s", TypeName(argument), wantedType)
}

// Arguments are the values given to a filter or test,
// like the 2 in round(2) or the length=10 in truncate(length=10).
type Arguments struct {
	Positional []any
	Named      map[string]any

	// Sandbox holds the limits the filter must keep to. It is nil when there are none.
	Sandbox *limits.Sandbox
}

// Bind matches the arguments to parameter names, in order.
// It returns one value per name. A name that was not given gets Undefined,
// so callers can tell "not given" apart from "given as none".
// Too many arguments, unknown names, or a name given twice are errors.
func (a Arguments) Bind(names ...string) ([]any, error) {
	if len(a.Positional) > len(names) {
		return nil, fmt.Errorf("takes at most %d arguments, got %d", len(names), len(a.Positional))
	}

	values := make([]any, len(names))
	for i := range values {
		values[i] = Undefined{Name: names[i]}
	}
	copy(values, a.Positional)

	for name, given := range a.Named {
		position := slices.Index(names, name)
		if position < 0 {
			return nil, fmt.Errorf("unknown argument %q", name)
		}
		if position < len(a.Positional) {
			return nil, fmt.Errorf("argument %q is given twice", name)
		}
		values[position] = given
	}
	return values, nil
}
