package parse

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/kashifkhan0771/joseki/token"
	"github.com/kashifkhan0771/joseki/tree"
)

// Expressions are read from the weakest operator to the strongest,
// the same order as Jinja. Each function reads its own operators
// and asks the next, stronger one for the parts in between.
//
//	a if b else c        parseExpression
//	or                   parseOr
//	and                  parseAnd
//	not                  parseNot
//	== != < > <= >= in   parseCompare
//	+ -                  parseAdd
//	~                    parseJoin
//	* / // %             parseMultiply
//	**                   parsePower
//	| filter, is test    parseUnary
//	- + (sign)           parseSign
//	.name [key] (call)   parseAfterValue
//	1, "a", x, [..]      parseValue

// words that can't be used as variable names
var reservedWords = []string{"and", "or", "not", "in", "is", "if", "else"}

// parseExpression reads a full expression, including "a if b else c".
func (p *parser) parseExpression() (tree.Expression, error) {
	defer func() { p.depth-- }()
	if err := p.goDeeper(); err != nil {
		return nil, err
	}
	value, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if !p.isWord("if") {
		return value, nil
	}

	start := p.advance()
	condition, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	node := &tree.InlineIf{Position: positionOf(start), Condition: condition, Then: value}
	if p.skipWord("else") {
		node.Else, err = p.parseExpression()
		if err != nil {
			return nil, err
		}
	}
	return node, nil
}

func (p *parser) parseOr() (tree.Expression, error) {
	return p.parseLeftToRight(p.parseAnd, "or")
}

func (p *parser) parseAnd() (tree.Expression, error) {
	return p.parseLeftToRight(p.parseNot, "and")
}

func (p *parser) parseNot() (tree.Expression, error) {
	if !p.isWord("not") {
		return p.parseCompare()
	}
	defer func() { p.depth-- }()
	if err := p.goDeeper(); err != nil {
		return nil, err
	}
	start := p.advance()
	value, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	return &tree.Unary{Position: positionOf(start), Operator: "not", Value: value}, nil
}

// parseCompare reads comparisons like a == b, a in b and a not in b.
// A chain like a < b < c means (a < b) and (b < c), the same as Jinja.
// In a chain the middle value is worked out twice.
func (p *parser) parseCompare() (tree.Expression, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}

	var result tree.Expression
	for {
		operatorToken := p.current()
		operator, found := p.readCompareOperator()
		if !found {
			break
		}
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}

		comparison := &tree.Binary{Position: positionOf(operatorToken), Operator: operator, Left: left, Right: right}
		if result == nil {
			result = comparison
		} else {
			result = &tree.Binary{Position: positionOf(operatorToken), Operator: "and", Left: result, Right: comparison}
		}
		left = right
	}

	if result == nil {
		return left, nil
	}
	return result, nil
}

// readCompareOperator moves past a comparison operator if there is one.
// "not in" is two words, so it is read here as one operator.
func (p *parser) readCompareOperator() (string, bool) {
	current := p.current()
	switch {
	case current.Kind == token.Operator && slices.Contains([]string{"==", "!=", "<", ">", "<=", ">="}, current.Value):
		p.advance()
		return current.Value, true
	case p.isWord("in"):
		p.advance()
		return "in", true
	case p.isWord("not") && p.peek().Kind == token.Name && p.peek().Value == "in":
		p.advance()
		p.advance()
		return "not in", true
	}
	return "", false
}

func (p *parser) parseAdd() (tree.Expression, error) {
	return p.parseLeftToRight(p.parseJoin, "+", "-")
}

// parseJoin reads ~, which joins values into one string.
func (p *parser) parseJoin() (tree.Expression, error) {
	return p.parseLeftToRight(p.parseMultiply, "~")
}

func (p *parser) parseMultiply() (tree.Expression, error) {
	return p.parseLeftToRight(p.parsePower, "*", "/", "//", "%")
}

func (p *parser) parsePower() (tree.Expression, error) {
	return p.parseLeftToRight(p.parseUnary, "**")
}

// parseLeftToRight reads "a op b op c" for the given operators,
// using readPart to read each part. It groups from the left: (a op b) op c.
// It works for word operators like "and" too.
func (p *parser) parseLeftToRight(readPart func() (tree.Expression, error), operators ...string) (tree.Expression, error) {
	left, err := readPart()
	if err != nil {
		return nil, err
	}
	for {
		current := p.current()
		isOperatorOrWord := current.Kind == token.Operator || current.Kind == token.Name
		if !isOperatorOrWord || !slices.Contains(operators, current.Value) {
			return left, nil
		}
		p.advance()

		right, err := readPart()
		if err != nil {
			return nil, err
		}
		left = &tree.Binary{Position: positionOf(current), Operator: current.Value, Left: left, Right: right}
	}
}

// parseUnary reads a value with an optional sign in front, then any filters and tests.
// Filters come after the sign, so -x|abs means abs(-x), the same as Jinja.
func (p *parser) parseUnary() (tree.Expression, error) {
	value, err := p.parseSign()
	if err != nil {
		return nil, err
	}

	for {
		switch {
		case p.skipOperator("|"):
			// a filter: value | name or value | name(arguments)
			nameToken := p.current()
			name, arguments, err := p.readNameAndArguments()
			if err != nil {
				return nil, err
			}
			value = &tree.Filter{Position: positionOf(nameToken), Value: value, Name: name, Arguments: arguments}

		case p.skipWord("is"):
			// a test: value is name, or value is not name(arguments)
			not := p.skipWord("not")
			nameToken := p.current()
			name, arguments, err := p.readNameAndArguments()
			if err != nil {
				return nil, err
			}
			value = &tree.Test{Position: positionOf(nameToken), Value: value, Name: name, Arguments: arguments, Not: not}

		default:
			return value, nil
		}
	}
}

// readNameAndArguments reads a filter or test name, with optional (arguments).
func (p *parser) readNameAndArguments() (string, tree.Arguments, error) {
	name, err := p.expectName()
	if err != nil {
		return "", tree.Arguments{}, err
	}
	if !p.isOperator("(") {
		return name, tree.Arguments{}, nil
	}
	arguments, err := p.parseArguments()
	return name, arguments, err
}

// parseSign reads -x or +x. Without a sign it reads a plain value.
func (p *parser) parseSign() (tree.Expression, error) {
	if !p.isOperator("-") && !p.isOperator("+") {
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		return p.parseAfterValue(value)
	}

	defer func() { p.depth-- }()
	if err := p.goDeeper(); err != nil {
		return nil, err
	}
	start := p.advance()
	value, err := p.parseSign()
	if err != nil {
		return nil, err
	}
	return &tree.Unary{Position: positionOf(start), Operator: start.Value, Value: value}, nil
}

// parseAfterValue reads what can follow a value, as many times as it appears:
// .name, .0, [key], [start:stop] and (arguments).
func (p *parser) parseAfterValue(value tree.Expression) (tree.Expression, error) {
	for {
		current := p.current()
		switch {
		case p.skipOperator("."):
			// .name is an attribute, .0 is an index
			next := p.current()
			switch next.Kind {
			case token.Name:
				p.advance()
				value = &tree.Attribute{Position: positionOf(next), Object: value, Name: next.Value}
			case token.Integer:
				number, err := p.parseInteger()
				if err != nil {
					return nil, err
				}
				value = &tree.Index{Position: positionOf(next), Object: value, Key: number}
			default:
				return nil, p.unexpected(`a name after "."`)
			}

		case p.skipOperator("["):
			var err error
			value, err = p.parseIndexOrSlice(current, value)
			if err != nil {
				return nil, err
			}

		case p.isOperator("("):
			arguments, err := p.parseArguments()
			if err != nil {
				return nil, err
			}
			value = &tree.Call{Position: positionOf(current), Function: value, Arguments: arguments}

		default:
			return value, nil
		}
	}
}

// parseIndexOrSlice reads what comes after "[":
// a key like [0] or ["name"], or a slice like [1:3], [:3] or [1:].
func (p *parser) parseIndexOrSlice(start token.Token, object tree.Expression) (tree.Expression, error) {
	var first tree.Expression
	if !p.isOperator(":") {
		var err error
		first, err = p.parseExpression()
		if err != nil {
			return nil, err
		}

		// no ":" means it is a plain index
		if !p.isOperator(":") {
			if err := p.expectOperator("]"); err != nil {
				return nil, err
			}
			return &tree.Index{Position: positionOf(start), Object: object, Key: first}, nil
		}
	}

	p.advance() // the ":"
	var stop tree.Expression
	if !p.isOperator("]") {
		var err error
		stop, err = p.parseExpression()
		if err != nil {
			return nil, err
		}
	}
	if err := p.expectOperator("]"); err != nil {
		return nil, err
	}
	return &tree.Slice{Position: positionOf(start), Object: object, Start: first, Stop: stop}, nil
}

// parseArguments reads (a, b, name=value).
// Named arguments must come after the plain ones.
func (p *parser) parseArguments() (tree.Arguments, error) {
	var arguments tree.Arguments
	p.advance() // the "("

	err := p.parseCommaList(")", func() error {
		// a name followed by "=" is a named argument
		current := p.current()
		if current.Kind == token.Name && p.peek().Kind == token.Operator && p.peek().Value == "=" {
			p.advance()
			p.advance()
			value, err := p.parseExpression()
			if err != nil {
				return err
			}
			arguments.Named = append(arguments.Named, tree.NamedArgument{Name: current.Value, Value: value})
			return nil
		}

		if len(arguments.Named) > 0 {
			return errorAt(current, "a plain argument can't come after a named argument")
		}
		value, err := p.parseExpression()
		if err != nil {
			return err
		}
		arguments.Positional = append(arguments.Positional, value)
		return nil
	})
	return arguments, err
}

// parseValue reads one plain value: a name, number, string,
// (grouped expression), [list] or {map}.
func (p *parser) parseValue() (tree.Expression, error) {
	current := p.current()
	position := positionOf(current)

	switch current.Kind {
	case token.Name:
		if slices.Contains(reservedWords, current.Value) {
			return nil, p.unexpected("a value")
		}
		p.advance()

		// true, false and none, in both Jinja spellings
		switch current.Value {
		case "true", "True":
			return &tree.Literal{Position: position, Value: true}, nil
		case "false", "False":
			return &tree.Literal{Position: position, Value: false}, nil
		case "none", "None":
			return &tree.Literal{Position: position, Value: nil}, nil
		}
		return &tree.Variable{Position: position, Name: current.Value}, nil

	case token.Integer:
		return p.parseInteger()

	case token.Float:
		p.advance()
		number, err := strconv.ParseFloat(current.Value, 64)
		if err != nil {
			return nil, errorAt(current, "number is too big")
		}
		return &tree.Literal{Position: position, Value: number}, nil

	case token.String:
		p.advance()
		return &tree.Literal{Position: position, Value: current.Value}, nil

	case token.Operator:
		switch current.Value {
		case "(":
			p.advance()
			value, err := p.parseExpression()
			if err != nil {
				return nil, err
			}
			if err := p.expectOperator(")"); err != nil {
				return nil, err
			}
			return value, nil
		case "[":
			return p.parseList()
		case "{":
			return p.parseMap()
		}
	}
	return nil, p.unexpected("a value")
}

func (p *parser) parseInteger() (tree.Expression, error) {
	current := p.advance()
	number, err := strconv.ParseInt(current.Value, 10, 64)
	if err != nil {
		return nil, errorAt(current, "number is too big")
	}
	return &tree.Literal{Position: positionOf(current), Value: number}, nil
}

// parseList reads [a, b, c].
func (p *parser) parseList() (tree.Expression, error) {
	start := p.advance()
	list := &tree.List{Position: positionOf(start)}
	err := p.parseCommaList("]", func() error {
		item, err := p.parseExpression()
		if err != nil {
			return err
		}
		list.Items = append(list.Items, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

// parseMap reads {key: value, key: value}.
func (p *parser) parseMap() (tree.Expression, error) {
	start := p.advance()
	result := &tree.Map{Position: positionOf(start)}
	err := p.parseCommaList("}", func() error {
		key, err := p.parseExpression()
		if err != nil {
			return err
		}
		if err := p.expectOperator(":"); err != nil {
			return err
		}
		value, err := p.parseExpression()
		if err != nil {
			return err
		}
		result.Entries = append(result.Entries, tree.MapEntry{Key: key, Value: value})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// parseCommaList reads items split by commas until the closer, like "]".
// A comma after the last item is fine. readItem reads one item.
func (p *parser) parseCommaList(closer string, readItem func() error) error {
	for !p.isOperator(closer) {
		if err := readItem(); err != nil {
			return err
		}
		if !p.skipOperator(",") {
			break
		}
	}
	if !p.skipOperator(closer) {
		return p.unexpected(fmt.Sprintf(`"," or %q`, closer))
	}
	return nil
}
