// Package tree holds the parts a parsed template is made of.
//
// There are two kinds of parts:
//   - Node: a piece of the template body, like text or an if block.
//   - Expression: something that gives a value, like user.name or 1 + 2.
package tree

import "fmt"

// Position is where a part starts in the template. Line and Column start at 1.
type Position struct {
	Line   int
	Column int
}

// Where returns the position. Every node and expression has it.
func (p Position) Where() Position { return p }

// Error is a problem at a place in the template.
// Err holds the first error when there is one, like an error from a Go function.
// File is the template the problem is in. It is set when the problem is in
// a template loaded by name, like one used by {% include %} or {% extends %}.
// Source is the text of that template, set when it could not be parsed.
// After that nobody else has the text, and it is needed to show the bad line.
type Error struct {
	Position
	File    string
	Source  string
	Message string
	Err     error
}

func (e *Error) Error() string {
	return fmt.Sprintf("line %d, column %d: %s", e.Line, e.Column, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

// Template is a whole parsed template.
//
// Extends is nil when the template has no parent.
// Blocks holds every {% block %} in the template, also the ones inside
// other tags, so they can be found without walking the body.
type Template struct {
	Extends *Extends
	Body    []Node
	Blocks  []*Block
}

// Extends is {% extends name %}. Name gives the parent template's name.
type Extends struct {
	Position
	Name Expression
}

// Node is one piece of the template body.
type Node interface {
	Where() Position
	isNode()
}

// Expression is anything that gives a value.
type Expression interface {
	Where() Position
	isExpression()
}

// ----- Nodes -----

// Text is plain text, written out as it is.
type Text struct {
	Position
	Value string
}

// Print is {{ value }}.
type Print struct {
	Position
	Value Expression
}

// If is {% if %} ... {% elif %} ... {% else %} ... {% endif %}.
// Branches are checked in order. Else runs when none of them match.
type If struct {
	Position
	Branches []IfBranch
	Else     []Node
}

// IfBranch is one "if" or "elif" part: a condition and what to show when it is true.
type IfBranch struct {
	Condition Expression
	Body      []Node
}

// For is {% for item in items %} ... {% else %} ... {% endfor %}.
//
// Names has one name ("item") or two ("key, value").
// Filter is the optional "if" part, like {% for x in items if x.active %}.
// Else runs when there was nothing to loop over.
type For struct {
	Position
	Names  []string
	Items  Expression
	Filter Expression
	Body   []Node
	Else   []Node
}

// Set is {% set name = value %}.
type Set struct {
	Position
	Name  string
	Value Expression
}

// Include is {% include name %}. It renders another template in this place.
//
// Name gives a template name, or a list of names where the first one found is used.
// IgnoreMissing is "ignore missing": render nothing if no template is found.
// WithoutContext is "without context": the template sees only globals,
// not the data or the values set here.
type Include struct {
	Position
	Name           Expression
	IgnoreMissing  bool
	WithoutContext bool
}

// Autoescape is {% autoescape true %} ... {% endautoescape %}.
// On says if values printed in the body are escaped.
type Autoescape struct {
	Position
	On   bool
	Body []Node
}

// Block is {% block name %} ... {% endblock %}.
// A child template can replace the body with a block of the same name.
type Block struct {
	Position
	Name string
	Body []Node
}

// Macro is {% macro name(parameters) %} ... {% endmacro %}.
// It is called like a function and gives its body as text.
type Macro struct {
	Position
	Name       string
	Parameters []Parameter
	Body       []Node
}

// Parameter is one name a macro takes. Default is nil when it has none.
type Parameter struct {
	Name    string
	Default Expression
}

// Import is {% import template as name %}.
type Import struct {
	Position
	Template Expression
	Name     string
}

// FromImport is {% from template import name, other as alias %}.
type FromImport struct {
	Position
	Template Expression
	Names    []ImportedName
}

// ImportedName is one name in a FromImport.
// Alias is what it is called here, the same as Name when there is no "as".
type ImportedName struct {
	Position
	Name  string
	Alias string
}

// ----- Expressions -----

// Literal is a fixed value written in the template:
// a string, int64, float64, bool, or nil for none.
type Literal struct {
	Position
	Value any
}

// Variable is a name, like user.
type Variable struct {
	Position
	Name string
}

// List is [a, b, c].
type List struct {
	Position
	Items []Expression
}

// Map is {"a": 1, "b": 2}.
type Map struct {
	Position
	Entries []MapEntry
}

// MapEntry is one key and value inside a Map.
type MapEntry struct {
	Key   Expression
	Value Expression
}

// Attribute is object.name.
type Attribute struct {
	Position
	Object Expression
	Name   string
}

// Index is object[key]. object.0 is also an Index.
type Index struct {
	Position
	Object Expression
	Key    Expression
}

// Slice is object[start:stop]. Start or Stop is nil when left out, like [:3].
type Slice struct {
	Position
	Object Expression
	Start  Expression
	Stop   Expression
}

// Call is function(arguments).
type Call struct {
	Position
	Function  Expression
	Arguments Arguments
}

// Filter is value | name(arguments).
type Filter struct {
	Position
	Value     Expression
	Name      string
	Arguments Arguments
}

// Test is value is name(arguments), or value is not name(arguments).
type Test struct {
	Position
	Value     Expression
	Name      string
	Arguments Arguments
	Not       bool
}

// Arguments are the values passed in (a, b, name=value).
type Arguments struct {
	Positional []Expression
	Named      []NamedArgument
}

// NamedArgument is name=value inside a call.
type NamedArgument struct {
	Name  string
	Value Expression
}

// Unary is an operator with one value: "not", "-" or "+".
type Unary struct {
	Position
	Operator string
	Value    Expression
}

// Binary is an operator with two values, like a + b or a and b.
// Operator is one of: or, and, ==, !=, <, >, <=, >=, in, "not in",
// +, -, ~, *, /, //, %, **.
type Binary struct {
	Position
	Operator string
	Left     Expression
	Right    Expression
}

// InlineIf is "then if condition else otherwise". Else is nil when left out.
type InlineIf struct {
	Position
	Condition Expression
	Then      Expression
	Else      Expression
}

// These empty methods mark which types are nodes and which are expressions,
// so Go stops us from putting an expression where a node should go.
func (*Text) isNode()       {}
func (*Print) isNode()      {}
func (*If) isNode()         {}
func (*For) isNode()        {}
func (*Set) isNode()        {}
func (*Include) isNode()    {}
func (*Autoescape) isNode() {}
func (*Block) isNode()      {}
func (*Macro) isNode()      {}
func (*Import) isNode()     {}
func (*FromImport) isNode() {}

func (*Literal) isExpression()   {}
func (*Variable) isExpression()  {}
func (*List) isExpression()      {}
func (*Map) isExpression()       {}
func (*Attribute) isExpression() {}
func (*Index) isExpression()     {}
func (*Slice) isExpression()     {}
func (*Call) isExpression()      {}
func (*Filter) isExpression()    {}
func (*Test) isExpression()      {}
func (*Unary) isExpression()     {}
func (*Binary) isExpression()    {}
func (*InlineIf) isExpression()  {}
