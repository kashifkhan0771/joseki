// Package parse reads a template and builds its tree.
//
// This file reads the template body: text, {{ }} and {% %} tags.
// expression.go reads the values inside them, like user.name | upper.
package parse

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kashifkhan0771/joseki/token"
	"github.com/kashifkhan0771/joseki/tree"
)

// Template reads the template source and returns its tree.
func Template(source string) (*tree.Template, error) {
	tokens, err := token.Split(source)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	extends, err := p.parseExtends()
	if err != nil {
		return nil, err
	}
	body, _, err := p.parseBody(token.Token{}, "")
	if err != nil {
		return nil, err
	}
	return &tree.Template{Extends: extends, Body: body, Blocks: p.blocks}, nil
}

// parser walks over the tokens one by one.
// The last token is always EOF, and we never move past it.
type parser struct {
	tokens   []token.Token
	position int

	// blocks are all the {% block %} tags read so far
	blocks []*tree.Block

	// inMacro is true while reading a macro body, where blocks are not allowed
	inMacro bool

	// depth is how many tags, brackets and signs we are inside of
	depth int
}

// maxDepth is how many tags, brackets and signs can be inside each other.
// Each level uses some of the stack, and Go can't recover when that runs out:
// without this, a template of many "(" would stop the whole program.
const maxDepth = 1000

// goDeeper is called when reading something that can hold more of itself.
// The caller must lower depth again when it is done.
func (p *parser) goDeeper() error {
	p.depth++
	if p.depth > maxDepth {
		return errorAt(p.current(), fmt.Sprintf("more than %d levels inside each other", maxDepth))
	}
	return nil
}

// parseBody reads nodes until it finds a {% tag %} whose word is in endWords,
// like "endif". It returns the nodes and the end word it stopped at.
// When it returns, the parser stands just after that end word.
//
// start and tagName are the tag that opened this body, like {% if %},
// used to say which tag is not closed. The last end word is the closing one.
// With no endWords, it reads to the end of the template.
func (p *parser) parseBody(start token.Token, tagName string, endWords ...string) ([]tree.Node, string, error) {
	defer func() { p.depth-- }()
	if err := p.goDeeper(); err != nil {
		return nil, "", err
	}

	var nodes []tree.Node
	for {
		current := p.current()
		switch current.Kind {
		case token.EOF:
			if len(endWords) > 0 {
				closing := endWords[len(endWords)-1]
				return nil, "", errorAt(start, fmt.Sprintf("{%% %s %%} is not closed, missing {%% %s %%}", tagName, closing))
			}
			return nodes, "", nil

		case token.Text:
			p.advance()
			nodes = append(nodes, &tree.Text{Position: positionOf(current), Value: current.Value})

		case token.PrintStart:
			node, err := p.parsePrint()
			if err != nil {
				return nil, "", err
			}
			nodes = append(nodes, node)

		case token.TagStart:
			// stop here if this tag is one of our end words
			word := p.peek()
			if word.Kind == token.Name && slices.Contains(endWords, word.Value) {
				p.advance() // the {%
				p.advance() // the end word
				return nodes, word.Value, nil
			}
			node, err := p.parseTag()
			if err != nil {
				return nil, "", err
			}
			nodes = append(nodes, node)

		default:
			return nil, "", p.unexpected("text, {{ or {%")
		}
	}
}

// parsePrint reads {{ value }}.
func (p *parser) parsePrint() (tree.Node, error) {
	start := p.advance()
	value, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if p.current().Kind != token.PrintEnd {
		return nil, p.unexpected(`"}}"`)
	}
	p.advance()
	return &tree.Print{Position: positionOf(start), Value: value}, nil
}

// parseTag reads a {% tag %} and picks the right reader by its first word.
func (p *parser) parseTag() (tree.Node, error) {
	start := p.advance()
	word := p.current()
	if word.Kind != token.Name {
		return nil, p.unexpected("a tag name")
	}
	p.advance()

	switch word.Value {
	case "if":
		return p.parseIf(start)
	case "for":
		return p.parseFor(start)
	case "set":
		return p.parseSet(start)
	case "include":
		return p.parseInclude(start)
	case "autoescape":
		return p.parseAutoescape(start)
	case "block":
		return p.parseBlock(start)
	case "macro":
		return p.parseMacro(start)
	case "import":
		return p.parseImport(start)
	case "from":
		return p.parseFromImport(start)
	case "extends":
		// Template already read the one that is allowed
		return nil, errorAt(start, "{% extends %} must come first in the template, and only once")
	}

	// an end word with no open tag, like a lonely {% endif %}
	if word.Value == "elif" || word.Value == "else" || strings.HasPrefix(word.Value, "end") {
		return nil, errorAt(word, fmt.Sprintf("unexpected {%% %s %%}", word.Value))
	}
	return nil, errorAt(word, fmt.Sprintf("unknown tag %q", word.Value))
}

// parseIf reads {% if a %} ... {% elif b %} ... {% else %} ... {% endif %}.
// The parser stands just after the "if".
func (p *parser) parseIf(start token.Token) (tree.Node, error) {
	node := &tree.If{Position: positionOf(start)}

	// read each "if" or "elif" branch: a condition, then a body
	for {
		condition, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		if err := p.expectTagEnd(); err != nil {
			return nil, err
		}
		body, endWord, err := p.parseBody(start, "if", "elif", "else", "endif")
		if err != nil {
			return nil, err
		}
		node.Branches = append(node.Branches, tree.IfBranch{Condition: condition, Body: body})

		if endWord == "elif" {
			continue
		}
		if endWord == "else" {
			if err := p.expectTagEnd(); err != nil {
				return nil, err
			}
			node.Else, _, err = p.parseBody(start, "if", "endif")
			if err != nil {
				return nil, err
			}
		}
		if err := p.expectTagEnd(); err != nil {
			return nil, err
		}
		return node, nil
	}
}

// parseFor reads {% for item in items if filter %} ... {% else %} ... {% endfor %}.
// The parser stands just after the "for".
func (p *parser) parseFor(start token.Token) (tree.Node, error) {
	node := &tree.For{Position: positionOf(start)}

	// one name, or two names split by a comma: "item" or "key, value"
	name, err := p.expectName()
	if err != nil {
		return nil, err
	}
	node.Names = []string{name}
	if p.skipOperator(",") {
		name, err := p.expectName()
		if err != nil {
			return nil, err
		}
		node.Names = append(node.Names, name)
	}

	if err := p.expectWord("in"); err != nil {
		return nil, err
	}

	// an "if" after the items filters them,
	// so don't read it as "a if b else c" here
	node.Items, err = p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.skipWord("if") {
		node.Filter, err = p.parseExpression()
		if err != nil {
			return nil, err
		}
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}

	// the loop body, then an optional else body
	body, endWord, err := p.parseBody(start, "for", "else", "endfor")
	if err != nil {
		return nil, err
	}
	node.Body = body
	if endWord == "else" {
		if err := p.expectTagEnd(); err != nil {
			return nil, err
		}
		node.Else, _, err = p.parseBody(start, "for", "endfor")
		if err != nil {
			return nil, err
		}
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return node, nil
}

// parseSet reads {% set name = value %}.
// The parser stands just after the "set".
func (p *parser) parseSet(start token.Token) (tree.Node, error) {
	name, err := p.expectName()
	if err != nil {
		return nil, err
	}
	if err := p.expectOperator("="); err != nil {
		return nil, err
	}
	value, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return &tree.Set{Position: positionOf(start), Name: name, Value: value}, nil
}

// ----- Small helpers for moving over tokens -----

func (p *parser) current() token.Token {
	return p.tokens[p.position]
}

// peek looks at the token after the current one, without moving.
func (p *parser) peek() token.Token {
	if p.position+1 < len(p.tokens) {
		return p.tokens[p.position+1]
	}
	return p.tokens[len(p.tokens)-1]
}

// advance moves to the next token and returns the one we were on.
func (p *parser) advance() token.Token {
	current := p.current()
	if current.Kind != token.EOF {
		p.position++
	}
	return current
}

func (p *parser) isOperator(operator string) bool {
	current := p.current()
	return current.Kind == token.Operator && current.Value == operator
}

func (p *parser) isWord(word string) bool {
	current := p.current()
	return current.Kind == token.Name && current.Value == word
}

// skipOperator moves past the operator if it is there, and says if it was.
func (p *parser) skipOperator(operator string) bool {
	if p.isOperator(operator) {
		p.advance()
		return true
	}
	return false
}

// skipWord moves past the word if it is there, and says if it was.
func (p *parser) skipWord(word string) bool {
	if p.isWord(word) {
		p.advance()
		return true
	}
	return false
}

func (p *parser) expectOperator(operator string) error {
	if !p.skipOperator(operator) {
		return p.unexpected(fmt.Sprintf("%q", operator))
	}
	return nil
}

func (p *parser) expectWord(word string) error {
	if !p.skipWord(word) {
		return p.unexpected(fmt.Sprintf("%q", word))
	}
	return nil
}

// expectName reads a name, like a variable or filter name.
// Words like "and" or "if" are not allowed as names.
func (p *parser) expectName() (string, error) {
	current := p.current()
	if current.Kind != token.Name || slices.Contains(reservedWords, current.Value) {
		return "", p.unexpected("a name")
	}
	p.advance()
	return current.Value, nil
}

func (p *parser) expectTagEnd() error {
	if p.current().Kind != token.TagEnd {
		return p.unexpected(`"%}"`)
	}
	p.advance()
	return nil
}

// unexpected makes an error like: expected "]" but found "}}".
func (p *parser) unexpected(expected string) error {
	current := p.current()
	return errorAt(current, fmt.Sprintf("expected %s but found %s", expected, describe(current)))
}

// describe writes a token the way a person would talk about it in an error.
func describe(found token.Token) string {
	switch found.Kind {
	case token.EOF:
		return "end of template"
	case token.Text:
		return "text"
	case token.String:
		return fmt.Sprintf("string %q", found.Value)
	default:
		return fmt.Sprintf("%q", found.Value)
	}
}

func errorAt(at token.Token, message string) error {
	return &tree.Error{Position: positionOf(at), Message: message}
}

func positionOf(at token.Token) tree.Position {
	return tree.Position{Line: at.Line, Column: at.Column}
}

// parseInclude reads {% include name [ignore missing] [with context | without context] %}.
// The parser stands just after the "include".
func (p *parser) parseInclude(start token.Token) (tree.Node, error) {
	name, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	node := &tree.Include{Position: positionOf(start), Name: name}

	if p.skipWord("ignore") {
		if err := p.expectWord("missing"); err != nil {
			return nil, err
		}
		node.IgnoreMissing = true
	}
	if p.skipWord("with") {
		if err := p.expectWord("context"); err != nil {
			return nil, err
		}
	} else if p.skipWord("without") {
		if err := p.expectWord("context"); err != nil {
			return nil, err
		}
		node.WithoutContext = true
	}

	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return node, nil
}

// parseAutoescape reads {% autoescape true %} ... {% endautoescape %}.
// Only true and false are allowed, not any value: a misspelled name would
// count as false, and quietly turn escaping off.
// The parser stands just after the "autoescape".
func (p *parser) parseAutoescape(start token.Token) (tree.Node, error) {
	node := &tree.Autoescape{Position: positionOf(start)}
	switch {
	case p.skipWord("true"), p.skipWord("True"):
		node.On = true
	case p.skipWord("false"), p.skipWord("False"):
	default:
		return nil, p.unexpected(`"true" or "false"`)
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}

	var err error
	node.Body, _, err = p.parseBody(start, "autoescape", "endautoescape")
	if err != nil {
		return nil, err
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return node, nil
}

// parseExtends reads {% extends name %} at the start of the template.
// Only blank text can come before it. It returns nil, and does not move,
// when the template does not start with this tag.
func (p *parser) parseExtends() (*tree.Extends, error) {
	first := p.position
	for p.current().Kind == token.Text && strings.TrimSpace(p.current().Value) == "" {
		p.advance()
	}
	word := p.peek()
	if p.current().Kind != token.TagStart || word.Kind != token.Name || word.Value != "extends" {
		p.position = first
		return nil, nil
	}

	start := p.advance() // the {%
	p.advance()          // the "extends"
	name, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return &tree.Extends{Position: positionOf(start), Name: name}, nil
}

// parseBlock reads {% block name %} ... {% endblock %}.
// The name can be repeated at the end: {% endblock name %}.
// The parser stands just after the "block".
func (p *parser) parseBlock(start token.Token) (tree.Node, error) {
	if p.inMacro {
		return nil, errorAt(start, "{% block %} can't be inside a {% macro %}")
	}
	name, err := p.expectName()
	if err != nil {
		return nil, err
	}
	for _, other := range p.blocks {
		if other.Name == name {
			return nil, errorAt(start, fmt.Sprintf("block %q is already defined on line %d", name, other.Line))
		}
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}

	// add it before reading the body, so a block with the same name
	// inside this one is caught too
	node := &tree.Block{Position: positionOf(start), Name: name}
	p.blocks = append(p.blocks, node)

	node.Body, _, err = p.parseBody(start, "block", "endblock")
	if err != nil {
		return nil, err
	}
	if err := p.expectNamedTagEnd(name); err != nil {
		return nil, err
	}
	return node, nil
}

// expectNamedTagEnd reads the end of a closing tag that may repeat the name
// of what it closes, like {% endblock name %}.
func (p *parser) expectNamedTagEnd(name string) error {
	if p.current().Kind == token.Name {
		if err := p.expectWord(name); err != nil {
			return err
		}
	}
	return p.expectTagEnd()
}

// parseMacro reads {% macro name(a, b=1) %} ... {% endmacro %}.
// The name can be repeated at the end: {% endmacro name %}.
// The parser stands just after the "macro".
func (p *parser) parseMacro(start token.Token) (tree.Node, error) {
	name, err := p.expectName()
	if err != nil {
		return nil, err
	}
	node := &tree.Macro{Position: positionOf(start), Name: name}

	if err := p.expectOperator("("); err != nil {
		return nil, err
	}
	err = p.parseCommaList(")", func() error {
		parameter, err := p.parseParameter(node.Parameters)
		node.Parameters = append(node.Parameters, parameter)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}

	// a macro can be inside another macro, so put the old value back after
	wasInMacro := p.inMacro
	p.inMacro = true
	node.Body, _, err = p.parseBody(start, "macro", "endmacro")
	p.inMacro = wasInMacro
	if err != nil {
		return nil, err
	}
	if err := p.expectNamedTagEnd(name); err != nil {
		return nil, err
	}
	return node, nil
}

// parseParameter reads one macro parameter: a name, or name=default.
// earlier are the parameters before it.
func (p *parser) parseParameter(earlier []tree.Parameter) (tree.Parameter, error) {
	start := p.current()
	name, err := p.expectName()
	if err != nil {
		return tree.Parameter{}, err
	}
	for _, other := range earlier {
		if other.Name == name {
			return tree.Parameter{}, errorAt(start, fmt.Sprintf("parameter %q is given twice", name))
		}
	}

	if p.skipOperator("=") {
		value, err := p.parseExpression()
		return tree.Parameter{Name: name, Default: value}, err
	}
	if len(earlier) > 0 && earlier[len(earlier)-1].Default != nil {
		return tree.Parameter{}, errorAt(start, "a parameter without a default can't come after one with a default")
	}
	return tree.Parameter{Name: name}, nil
}

// parseImport reads {% import template as name %}.
// The parser stands just after the "import".
func (p *parser) parseImport(start token.Token) (tree.Node, error) {
	template, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if err := p.expectWord("as"); err != nil {
		return nil, err
	}
	name, err := p.expectName()
	if err != nil {
		return nil, err
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return &tree.Import{Position: positionOf(start), Template: template, Name: name}, nil
}

// parseFromImport reads {% from template import name, other as alias %}.
// The parser stands just after the "from".
func (p *parser) parseFromImport(start token.Token) (tree.Node, error) {
	template, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if err := p.expectWord("import"); err != nil {
		return nil, err
	}

	node := &tree.FromImport{Position: positionOf(start), Template: template}
	for {
		imported := tree.ImportedName{Position: positionOf(p.current())}
		imported.Name, err = p.expectName()
		if err != nil {
			return nil, err
		}
		imported.Alias = imported.Name
		if p.skipWord("as") {
			imported.Alias, err = p.expectName()
			if err != nil {
				return nil, err
			}
		}
		node.Names = append(node.Names, imported)
		if !p.skipOperator(",") {
			break
		}
	}
	if err := p.expectTagEnd(); err != nil {
		return nil, err
	}
	return node, nil
}
