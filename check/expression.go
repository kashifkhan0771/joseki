package check

import (
	"reflect"

	"github.com/kashifkhan0771/joseki/filters"
	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// expression checks an expression and returns what is known about its value.
// A name that does not exist is a problem.
func (c *checker) expression(expression tree.Expression) kind {
	found, missing := c.maybeMissing(expression)
	if missing != "" {
		c.report(expression, "%s", missing)
	}
	return found
}

// maybeMissing is expression for places where a missing value is fine, like
// before the default filter. missing says what is missing, empty if nothing is.
// Problems deeper inside the expression are still reported.
func (c *checker) maybeMissing(expression tree.Expression) (found kind, missing string) {
	defer func() { c.depth-- }()
	if !c.goDeeper(expression) {
		return kind{}, ""
	}

	switch e := expression.(type) {
	case *tree.Literal:
		if e.Value != nil {
			return kind{goType: reflect.TypeOf(e.Value)}, ""
		}

	case *tree.Variable:
		return c.variable(e.Name)

	case *tree.List:
		for _, item := range e.Items {
			c.expression(item)
		}

	case *tree.Map:
		for _, entry := range e.Entries {
			c.expression(entry.Key)
			c.expression(entry.Value)
		}

	case *tree.Attribute:
		return c.attribute(e, c.expression(e.Object), e.Name)

	case *tree.Index:
		return c.index(e)

	case *tree.Slice:
		object := c.expression(e.Object)
		for _, bound := range []tree.Expression{e.Start, e.Stop} {
			if bound != nil {
				c.expression(bound)
			}
		}
		return listLike(object), ""

	case *tree.Call:
		return c.call(e), ""

	case *tree.Filter:
		return c.filter(e), ""

	case *tree.Test:
		if e.Name == "defined" || e.Name == "undefined" {
			c.maybeMissing(e.Value)
		} else {
			c.expression(e.Value)
		}
		c.arguments(e.Arguments)
		if _, known := c.settings.Tests[e.Name]; !known {
			c.report(e, "unknown test %q", e.Name)
		}

	case *tree.Unary:
		c.expression(e.Value)

	case *tree.Binary:
		return c.binary(e), ""

	case *tree.InlineIf:
		c.expression(e.Condition)
		var then, otherwise kind
		result := c.always(e.Condition)
		if result != alwaysFalse {
			then = c.expression(e.Then)
		}
		if result != alwaysTrue && e.Else != nil {
			otherwise = c.expression(e.Else)
		}
		return either(then, otherwise), ""
	}
	return kind{}, ""
}

// either is what we know about a value that is one of two.
func either(a, b kind) kind {
	if a == b {
		return a
	}
	return kind{}
}

// find looks for a name set inside the template, the newest first.
func (c *checker) find(name string) (kind, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if found, ok := c.scopes[i][name]; ok {
			return found, true
		}
	}
	result, found, _ := value.AttributeType(c.data, name)
	if c.data != nil && found {
		return kind{goType: result}, true
	}
	return kind{}, false
}

// variable finds a name in the same order as rendering does:
// names set in the template, then the data, then globals.
func (c *checker) variable(name string) (found kind, missing string) {
	global, isGlobal := c.settings.Globals[name]
	if found, ok := c.find(name); ok {
		inner := value.InnerType(c.data)
		if isGlobal && inner != nil && inner.Kind() == reflect.Map {
			return kind{}, "" // the map may not have this key, and then it is the global
		}
		return found, ""
	}
	if isGlobal {
		return kind{goType: value.KnownType(reflect.TypeOf(global))}, ""
	}
	if c.data == nil || !c.checkNames {
		return kind{}, ""
	}
	return kind{}, quote(name) + " is undefined"
}

// attribute checks object.name.
func (c *checker) attribute(at placed, object kind, name string) (found kind, missing string) {
	switch {
	case object.module != nil:
		found, ok := object.module.names[name]
		if !ok {
			return kind{}, "template " + quote(object.module.file) + " has no " + quote(name)
		}
		return found, ""
	case object.goType == nil:
		return kind{}, ""
	}

	result, ok, isMethod := value.AttributeType(object.goType, name)
	if !ok {
		return kind{}, typeName(object.goType) + " has no " + quote(name)
	}
	if isMethod {
		c.method(at, name)
	}
	return kind{goType: result}, ""
}

// method reports a method that the sandbox does not allow.
func (c *checker) method(at placed, name string) {
	if err := c.settings.Sandbox.CheckMethod(name); err != nil {
		c.report(at, "%v", err)
	}
}

// index checks object[key].
func (c *checker) index(e *tree.Index) (found kind, missing string) {
	object, key := c.expression(e.Object), c.expression(e.Key)
	inner := value.InnerType(object.goType)

	if inner != nil && inner.Kind() == reflect.Map {
		return kind{goType: value.KnownType(inner.Elem())}, ""
	}
	// a fixed string key works like an attribute: user["name"] is user.name
	if name, isFixed := fixedName(e.Key); isFixed {
		return c.attribute(e, object, name)
	}
	if inner == nil || key.goType == nil || key.goType.Kind() != reflect.Int64 {
		return kind{}, ""
	}
	switch inner.Kind() {
	case reflect.Slice, reflect.Array, reflect.String:
		item, _, _ := value.ItemTypes(inner)
		return kind{goType: item}, ""
	}
	return kind{}, ""
}

// listLike is what we know about a part of a list, or the same list in another order.
func listLike(list kind) kind {
	inner := value.InnerType(list.goType)
	if inner == nil {
		return kind{}
	}
	switch inner.Kind() {
	case reflect.Slice, reflect.Array:
		return kind{goType: reflect.SliceOf(inner.Elem())}
	}
	return kind{}
}

// call checks function(arguments).
func (c *checker) call(e *tree.Call) kind {
	c.arguments(e.Arguments)

	var function kind
	if attribute, isAttribute := e.Function.(*tree.Attribute); isAttribute {
		// a method call, like user.greet("hi")
		object := c.expression(attribute.Object)
		if result, found := value.MethodResult(object.goType, attribute.Name); found {
			c.method(attribute, attribute.Name)
			c.noNamedArguments(e)
			return kind{goType: result}
		}
		var missing string
		function, missing = c.attribute(attribute, object, attribute.Name)
		if missing != "" {
			c.report(attribute, "%s", missing)
		}
	} else {
		function = c.expression(e.Function)
	}

	switch {
	case function.super != nil:
		c.super(e, function.super)
	case function.macro != nil:
		c.macroCall(e, function.macro)
	case function.module != nil:
		c.report(e, "can't call template %q, it is not a function", function.module.file)
	case function.goType != nil && function.goType.Kind() != reflect.Func:
		c.report(e, "can't call %s, it is not a function", typeName(function.goType))
	case function.goType != nil:
		c.noNamedArguments(e)
		return kind{goType: value.CallResult(function.goType)}
	}
	return kind{}
}

func (c *checker) noNamedArguments(e *tree.Call) {
	if len(e.Arguments.Named) > 0 {
		c.report(e, "named arguments only work with macros, filters and tests")
	}
}

// macroCall checks that a macro can take these arguments.
func (c *checker) macroCall(e *tree.Call, macro *tree.Macro) {
	names := make([]string, len(macro.Parameters))
	for i, parameter := range macro.Parameters {
		names[i] = parameter.Name
	}
	// Bind only looks at the names and the count, so the values can stay empty
	given := value.Arguments{Positional: make([]any, len(e.Arguments.Positional)), Named: map[string]any{}}
	for _, named := range e.Arguments.Named {
		given.Named[named.Name] = nil
	}
	if _, err := given.Bind(names...); err != nil {
		c.report(e, "macro %s: %v", macro.Name, err)
	}
}

// super checks the parent's version of a block, where super() is called.
func (c *checker) super(e *tree.Call, super *superBlock) {
	if len(super.parents) == 0 {
		c.report(e, "super() has nothing to show, no parent template has a block %q", super.block.Name)
		return
	}
	if super.checked {
		return
	}
	super.checked = true
	savedBlocks := c.blocks
	c.blocks = super.blocks
	c.block(super.block, super.parents)
	c.blocks = savedBlocks
}

func (c *checker) arguments(arguments tree.Arguments) {
	for _, argument := range arguments.Positional {
		c.expression(argument)
	}
	for _, named := range arguments.Named {
		c.expression(named.Value)
	}
}

func (c *checker) filter(e *tree.Filter) kind {
	var input kind
	if e.Name == "default" || e.Name == "d" {
		c.maybeMissing(e.Value)
	} else {
		input = c.expression(e.Value)
	}
	c.arguments(e.Arguments)

	filter, known := c.settings.Filters[e.Name]
	if !known {
		c.report(e, "unknown filter %q", e.Name)
		return kind{}
	}

	// These filters give back the same items, so looping over a sorted list
	// still knows its type. A filter the user put in their place may not.
	if !isBuiltin(e.Name, filter) {
		return kind{}
	}
	switch e.Name {
	case "sort", "reverse", "list":
		return listLike(input)
	case "first", "last":
		if items := listLike(input); items.goType != nil {
			return kind{goType: value.KnownType(items.goType.Elem())}
		}
	}
	return kind{}
}

var builtinFilters = filters.Builtin()

func isBuiltin(name string, filter filters.Filter) bool {
	builtin, found := builtinFilters[name]
	return found && reflect.ValueOf(builtin).Pointer() == reflect.ValueOf(filter).Pointer()
}

func (c *checker) binary(e *tree.Binary) kind {
	left := c.expression(e.Left)
	switch e.Operator {
	case "and":
		// the right side only runs when the left side is true
		if c.always(e.Left) == alwaysFalse {
			return left
		}
		return either(left, c.expression(e.Right))
	case "or":
		if c.always(e.Left) == alwaysTrue {
			return left
		}
		return either(left, c.expression(e.Right))
	}
	c.expression(e.Right)
	return kind{}
}

// certainty is what a condition gives, when that is known before rendering.
type certainty int

const (
	unsure certainty = iota
	alwaysTrue
	alwaysFalse
)

func (known certainty) not() certainty {
	switch known {
	case alwaysTrue:
		return alwaysFalse
	case alwaysFalse:
		return alwaysTrue
	}
	return unsure
}

// maxConditionDepth is how deep always looks into "and", "or" and "not".
// It runs again for each part of a condition, so a deep one would be slow.
const maxConditionDepth = 20

// always finds conditions that ask about a name that can't exist, like
// {% if user.nickname is defined %} when User has no nickname. The body never
// runs then, so using the name in there is not a problem. Templates shared by
// many pages do this.
func (c *checker) always(condition tree.Expression) certainty {
	return c.alwaysWithin(condition, maxConditionDepth)
}

func (c *checker) alwaysWithin(condition tree.Expression, depth int) certainty {
	if depth == 0 {
		return unsure
	}
	switch e := condition.(type) {
	case *tree.Test:
		if (e.Name != "defined" && e.Name != "undefined") || !c.surelyMissing(e.Value) {
			return unsure
		}
		if (e.Name == "undefined") != e.Not {
			return alwaysTrue
		}
		return alwaysFalse

	case *tree.Unary:
		if e.Operator == "not" {
			return c.alwaysWithin(e.Value, depth-1).not()
		}

	case *tree.Binary:
		// "a and b" is false when one side is, "a or b" is true when one side is
		decides := alwaysFalse
		if e.Operator == "or" {
			decides = alwaysTrue
		} else if e.Operator != "and" {
			return unsure
		}
		left, right := c.alwaysWithin(e.Left, depth-1), c.alwaysWithin(e.Right, depth-1)
		if left == decides || right == decides {
			return decides
		}
		if left != unsure && right != unsure {
			return decides.not()
		}
	}
	return unsure
}

// surelyMissing says if a name like user.nickname can't exist.
func (c *checker) surelyMissing(expression tree.Expression) bool {
	var names []*tree.Attribute
	for {
		attribute, isAttribute := expression.(*tree.Attribute)
		if !isAttribute {
			break
		}
		names = append(names, attribute)
		expression = attribute.Object
	}
	variable, isVariable := expression.(*tree.Variable)
	if !isVariable {
		return false
	}

	found, missing := c.variable(variable.Name)
	for i := len(names) - 1; i >= 0 && missing == ""; i-- {
		found, missing = c.attribute(names[i], found, names[i].Name)
	}
	return missing != ""
}

func quote(name string) string { return `"` + name + `"` }

// typeName names a type in messages: "string", "list", or the Go name like main.User.
func typeName(t reflect.Type) string {
	inner := value.InnerType(t)
	switch inner {
	case nil:
		return "this value"
	case reflect.TypeFor[loopVariable]():
		return "this loop"
	}
	return value.TypeName(reflect.Zero(inner).Interface())
}
