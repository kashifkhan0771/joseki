package render

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// evaluate works out the value of an expression.
// In strict mode a missing value is an error.
func (r *renderer) evaluate(expression tree.Expression) (any, error) {
	result, err := r.evaluateMaybeMissing(expression)
	if err != nil {
		return nil, err
	}
	missing, isMissing := result.(value.Undefined)
	if !isMissing || !r.settings.Strict {
		return result, nil
	}
	if missing.Name == "" {
		return nil, r.errorAt(expression, errors.New("this gives no value"))
	}
	return nil, r.errorAt(expression, fmt.Errorf("%q is undefined", missing.Name))
}

// evaluateInput works out the value a filter or test is used on.
// handlesMissing is for the few that are there to deal with a missing value,
// so it is not an error for them, even in strict mode.
func (r *renderer) evaluateInput(input tree.Expression, handlesMissing bool) (any, error) {
	if handlesMissing {
		return r.evaluateMaybeMissing(input)
	}
	return r.evaluate(input)
}

// evaluateMaybeMissing works out the value of an expression.
// The result is Undefined when it is missing, also in strict mode.
func (r *renderer) evaluateMaybeMissing(expression tree.Expression) (any, error) {
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > maxDepth {
		return nil, r.errorAt(expression, errTooDeep)
	}

	switch e := expression.(type) {
	case *tree.Literal:
		return e.Value, nil

	case *tree.Variable:
		result, err := r.lookup(e.Name)
		if err != nil {
			return nil, r.errorAt(e, err)
		}
		if loop, isLoop := result.(*loopState); isLoop {
			return loop.all(), nil
		}
		return result, nil

	case *tree.List:
		items := make([]any, len(e.Items))
		for i, item := range e.Items {
			result, err := r.evaluate(item)
			if err != nil {
				return nil, err
			}
			items[i] = result
		}
		return r.checkBuilt(e, items)

	case *tree.Map:
		result := make(map[string]any, len(e.Entries))
		for _, entry := range e.Entries {
			key, err := r.evaluate(entry.Key)
			if err != nil {
				return nil, err
			}
			name, isString := value.String(key)
			if !isString {
				return nil, r.errorAt(entry.Key, fmt.Errorf("map keys must be strings, got %s", value.TypeName(key)))
			}
			result[name], err = r.evaluate(entry.Value)
			if err != nil {
				return nil, err
			}
		}
		return r.checkBuilt(e, result)

	case *tree.Attribute:
		if loop, isLoop := r.findLoop(e.Object); isLoop {
			return loop.attribute(e.Name), nil
		}
		object, err := r.evaluate(e.Object)
		if err != nil {
			return nil, err
		}
		result, err := value.Attribute(object, e.Name, r.settings.Sandbox)
		if err != nil {
			return nil, r.errorAt(e, err)
		}
		return result, nil

	case *tree.Index:
		object, key, err := r.evaluateTwo(e.Object, e.Key)
		if err != nil {
			return nil, err
		}
		result, err := value.Index(object, key, r.settings.Sandbox)
		if err != nil {
			return nil, r.errorAt(e, err)
		}
		return result, nil

	case *tree.Slice:
		return r.evaluateSlice(e)

	case *tree.Call:
		return r.evaluateCall(e)

	case *tree.Filter:
		return r.evaluateFilter(e)

	case *tree.Test:
		return r.evaluateTest(e)

	case *tree.Unary:
		return r.evaluateUnary(e)

	case *tree.Binary:
		return r.evaluateBinary(e)

	case *tree.InlineIf:
		condition, err := r.evaluate(e.Condition)
		if err != nil {
			return nil, err
		}
		if value.IsTrue(condition) {
			return r.evaluate(e.Then)
		}
		if e.Else == nil {
			return value.Undefined{}, nil
		}
		return r.evaluate(e.Else)
	}
	return nil, fmt.Errorf("unknown expression type %T", expression)
}

// lookup finds a name: first in values set inside the template (newest first),
// then in the data, then in globals.
func (r *renderer) lookup(name string) (any, error) {
	for i := len(r.scopes) - 1; i >= 0; i-- {
		if found, ok := r.scopes[i][name]; ok {
			return found, nil
		}
	}

	found, err := value.Attribute(r.data, name, r.settings.Sandbox)
	if err != nil {
		return nil, err
	}
	if !value.IsUndefined(found) {
		return found, nil
	}

	if global, ok := r.settings.Globals[name]; ok {
		return global, nil
	}
	return value.Undefined{Name: name}, nil
}

// findLoop checks if an expression is the "loop" variable of a for loop.
func (r *renderer) findLoop(expression tree.Expression) (*loopState, bool) {
	variable, isVariable := expression.(*tree.Variable)
	if !isVariable || variable.Name != "loop" {
		return nil, false
	}
	for i := len(r.scopes) - 1; i >= 0; i-- {
		if found, ok := r.scopes[i]["loop"]; ok {
			loop, isLoop := found.(*loopState)
			return loop, isLoop
		}
	}
	return nil, false
}

// evaluateTwo works out two expressions, one after the other.
func (r *renderer) evaluateTwo(first, second tree.Expression) (any, any, error) {
	firstValue, err := r.evaluate(first)
	if err != nil {
		return nil, nil, err
	}
	secondValue, err := r.evaluate(second)
	if err != nil {
		return nil, nil, err
	}
	return firstValue, secondValue, nil
}

func (r *renderer) evaluateSlice(e *tree.Slice) (any, error) {
	object, err := r.evaluate(e.Object)
	if err != nil {
		return nil, err
	}

	// start and stop are optional, nil means "not given"
	var start, stop any
	if e.Start != nil {
		if start, err = r.evaluate(e.Start); err != nil {
			return nil, err
		}
	}
	if e.Stop != nil {
		if stop, err = r.evaluate(e.Stop); err != nil {
			return nil, err
		}
	}

	result, err := value.Slice(object, start, stop)
	if err != nil {
		return nil, r.errorAt(e, err)
	}
	return result, nil
}

// evaluateCall calls a Go function or a macro: function(arguments).
// For object.method(arguments) it calls the method on the object.
func (r *renderer) evaluateCall(e *tree.Call) (any, error) {
	arguments, err := r.evaluateArguments(e.Arguments)
	if err != nil {
		return nil, err
	}

	// a method call, like user.greet("hi")
	if attribute, isAttribute := e.Function.(*tree.Attribute); isAttribute {
		object, err := r.evaluate(attribute.Object)
		if err != nil {
			return nil, err
		}
		if method, found := value.Method(object, attribute.Name); found {
			if err := r.settings.Sandbox.CheckMethod(attribute.Name); err != nil {
				return nil, r.errorAt(attribute, err)
			}
			return r.callGo(e, method, arguments)
		}
	}

	// a macro, or a plain function, like a global or a value from the data
	function, err := r.evaluate(e.Function)
	if err != nil {
		return nil, err
	}
	if missing, isMissing := function.(value.Undefined); isMissing {
		return nil, r.errorAt(e, fmt.Errorf("%q is undefined, can't call it", missing.Name))
	}
	if macro, isMacro := function.(macro); isMacro {
		result, err := macro(arguments)
		if err != nil {
			return nil, r.errorAt(e, err)
		}
		return result, nil
	}
	goFunction := reflect.ValueOf(function)
	if goFunction.Kind() != reflect.Func || goFunction.IsNil() {
		return nil, r.errorAt(e, fmt.Errorf("can't call %s, it is not a function", value.TypeName(function)))
	}
	return r.callGo(e, goFunction, arguments)
}

// callGo calls a Go function or method. Go does not keep the names of
// parameters, so named arguments can't work here.
func (r *renderer) callGo(e *tree.Call, function reflect.Value, arguments value.Arguments) (any, error) {
	if len(arguments.Named) > 0 {
		return nil, r.errorAt(e, fmt.Errorf("named arguments only work with macros, filters and tests"))
	}
	result, err := value.Call(function, arguments.Positional)
	if err != nil {
		return nil, r.errorAt(e, err)
	}
	return r.checkBuiltText(e, result)
}

func (r *renderer) evaluateFilter(e *tree.Filter) (any, error) {
	filter, found := r.settings.Filters[e.Name]
	if !found {
		return nil, r.errorAt(e, fmt.Errorf("unknown filter %q", e.Name))
	}
	input, err := r.evaluateInput(e.Value, e.Name == "default" || e.Name == "d")
	if err != nil {
		return nil, err
	}
	arguments, err := r.evaluateArguments(e.Arguments)
	if err != nil {
		return nil, err
	}

	result, err := filter(input, arguments)
	if err != nil {
		return nil, r.errorAt(e, fmt.Errorf("filter %s: %w", e.Name, err))
	}
	return r.checkBuiltText(e, result)
}

func (r *renderer) evaluateTest(e *tree.Test) (any, error) {
	test, found := r.settings.Tests[e.Name]
	if !found {
		return nil, r.errorAt(e, fmt.Errorf("unknown test %q", e.Name))
	}
	input, err := r.evaluateInput(e.Value, e.Name == "defined" || e.Name == "undefined")
	if err != nil {
		return nil, err
	}
	arguments, err := r.evaluateArguments(e.Arguments)
	if err != nil {
		return nil, err
	}

	passed, err := test(input, arguments)
	if err != nil {
		return nil, r.errorAt(e, fmt.Errorf("test %s: %w", e.Name, err))
	}
	if e.Not {
		return !passed, nil
	}
	return passed, nil
}

// evaluateArguments works out all values passed in (a, b, name=value).
func (r *renderer) evaluateArguments(arguments tree.Arguments) (value.Arguments, error) {
	result := value.Arguments{Sandbox: r.settings.Sandbox}
	for _, argument := range arguments.Positional {
		found, err := r.evaluate(argument)
		if err != nil {
			return value.Arguments{}, err
		}
		result.Positional = append(result.Positional, found)
	}

	if len(arguments.Named) > 0 {
		result.Named = make(map[string]any, len(arguments.Named))
	}
	for _, named := range arguments.Named {
		found, err := r.evaluate(named.Value)
		if err != nil {
			return value.Arguments{}, err
		}
		result.Named[named.Name] = found
	}
	return result, nil
}

func (r *renderer) evaluateUnary(e *tree.Unary) (any, error) {
	operand, err := r.evaluate(e.Value)
	if err != nil {
		return nil, err
	}
	if e.Operator == "not" {
		return !value.IsTrue(operand), nil
	}

	// - and + only work on numbers
	if number, ok := value.Integer(operand); ok {
		if e.Operator == "-" {
			return -number, nil
		}
		return number, nil
	}
	if number, ok := value.Float(operand); ok {
		if e.Operator == "-" {
			return -number, nil
		}
		return number, nil
	}
	return nil, r.errorAt(e, fmt.Errorf("can't use %s on %s", e.Operator, value.TypeName(operand)))
}

func (r *renderer) evaluateBinary(e *tree.Binary) (any, error) {
	left, err := r.evaluate(e.Left)
	if err != nil {
		return nil, err
	}

	// "and" and "or" stop early, and give back one of the two values,
	// the same as Jinja: {{ name or "guest" }} shows the name, or "guest"
	switch e.Operator {
	case "and":
		if !value.IsTrue(left) {
			return left, nil
		}
		return r.evaluate(e.Right)
	case "or":
		if value.IsTrue(left) {
			return left, nil
		}
		return r.evaluate(e.Right)
	}

	right, err := r.evaluate(e.Right)
	if err != nil {
		return nil, err
	}
	result, err := applyOperator(e.Operator, left, right, r.settings.Sandbox)
	if err != nil {
		return nil, r.errorAt(e, err)
	}
	return r.checkBuilt(e, result)
}

// checkBuilt checks a value the template made itself, like a list or joined
// text, against the size limit. at is the expression that made it.
func (r *renderer) checkBuilt(at tree.Expression, built any) (any, error) {
	if r.settings.Sandbox == nil {
		return built, nil
	}
	// work outside of loops can be slow too, when the values are big
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	switch built.(type) {
	case string, escape.SafeString, []any, map[string]any:
	default:
		return built, nil // a number or bool is always small
	}
	size := value.TextSize(built, r.settings.Sandbox.MaxOutputBytes)
	if err := r.settings.Sandbox.CheckSize(size); err != nil {
		return nil, r.errorAt(at, err)
	}
	return built, nil
}

// checkBuiltText is checkBuilt for what a filter or function gives back.
// It checks only text. A list there holds the same items as before, like a
// sorted list of articles, and it can be big without the template's doing.
func (r *renderer) checkBuiltText(at tree.Expression, result any) (any, error) {
	if _, isText := value.String(result); isText {
		return r.checkBuilt(at, result)
	}
	return result, nil
}
