// Package token splits template source into small pieces called tokens.
// Every token remembers its line and column, for good error messages.
package token

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kashifkhan0771/joseki/tree"
)

// Kind says what sort of token it is.
type Kind int

const (
	EOF        Kind = iota // end of the template
	Text                   // plain text outside of tags
	PrintStart             // {{
	PrintEnd               // }}
	TagStart               // {%
	TagEnd                 // %}
	Name                   // user, if, for, true ...
	Integer                // 42
	Float                  // 3.14
	String                 // "hello" (Value holds the text without quotes)
	Operator               // + == ( . | and so on
)

var kindNames = [...]string{"EOF", "Text", "PrintStart", "PrintEnd", "TagStart", "TagEnd", "Name", "Integer", "Float", "String", "Operator"}

func (kind Kind) String() string {
	if int(kind) < len(kindNames) {
		return kindNames[kind]
	}
	return fmt.Sprintf("Kind(%d)", int(kind))
}

// Token is one piece of the template. Line and Column start at 1.
type Token struct {
	Kind   Kind
	Value  string
	Line   int
	Column int
}

// Operators made of two characters are checked before single ones,
// so "==" is not read as two "=".
var twoCharOperators = []string{"==", "!=", "<=", ">=", "//", "**"}

const oneCharOperators = "+-*/%~<>=()[]{}.,:|"

type splitter struct {
	source       string
	position     int
	tokens       []Token
	lineStarts   []int // byte offset where each line starts
	trimNextText bool  // last tag ended with "-", so trim spaces at the start of the next text

	// the last place lineAndColumn was asked about
	lastOffset int
	lastColumn int
}

// Split splits the template source into tokens.
// The last token is always EOF.
func Split(source string) ([]Token, error) {
	s := &splitter{source: source, lineStarts: []int{0}, lastColumn: 1}

	// remember where each line starts,
	// so we can turn a byte offset into a line and column later
	for i := 0; i < len(source); i++ {
		if source[i] == '\n' {
			s.lineStarts = append(s.lineStarts, i+1)
		}
	}

	if err := s.run(); err != nil {
		return nil, err
	}
	return s.tokens, nil
}

func (s *splitter) run() error {
	for {
		// everything before the next tag is plain text
		start := s.nextTag()
		if start < 0 {
			s.addText(s.source[s.position:], s.position, false)
			break
		}
		trimBefore := start+2 < len(s.source) && s.source[start+2] == '-'
		s.addText(s.source[s.position:start], s.position, trimBefore)

		var err error
		switch s.source[start+1] {
		case '#':
			err = s.skipComment(start)
		case '{':
			err = s.readTag(start, PrintStart, PrintEnd, "}}")
		case '%':
			if s.isRawTag(start) {
				err = s.readRaw(start)
			} else {
				err = s.readTag(start, TagStart, TagEnd, "%}")
			}
		}
		if err != nil {
			return err
		}
	}
	s.addToken(EOF, "", len(s.source))
	return nil
}

// nextTag returns where the next "{{", "{%" or "{#" starts, or -1 if none.
func (s *splitter) nextTag() int {
	for i := s.position; i+1 < len(s.source); i++ {
		if s.source[i] != '{' {
			continue
		}
		switch s.source[i+1] {
		case '{', '%', '#':
			return i
		}
	}
	return -1
}

// addText adds a text token, after applying whitespace control.
// trimRight is true when the next tag starts with "-", like "{{-".
func (s *splitter) addText(text string, offset int, trimRight bool) {
	if s.trimNextText {
		trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
		offset += len(text) - len(trimmed)
		text = trimmed
		s.trimNextText = false
	}
	if trimRight {
		text = strings.TrimRightFunc(text, unicode.IsSpace)
	}
	if text != "" {
		s.addToken(Text, text, offset)
	}
}

// skipComment skips a {# ... #} comment. Comments make no tokens.
func (s *splitter) skipComment(start int) error {
	end := strings.Index(s.source[start+2:], "#}")
	if end < 0 {
		return s.errorAt(start, "comment is not closed, missing #}")
	}
	end += start + 2 // now end points at "#}"

	s.trimNextText = end > start+2 && s.source[end-1] == '-'
	s.position = end + 2
	return nil
}

// readTag reads a {{ ... }} or {% ... %} tag and everything inside it.
func (s *splitter) readTag(start int, openKind, closeKind Kind, closer string) error {
	s.addToken(openKind, s.source[start:start+2], start)
	s.position = start + 2
	if s.position < len(s.source) && s.source[s.position] == '-' {
		s.position++
	}

	for {
		s.skipSpaces()
		if s.position >= len(s.source) {
			return s.errorAt(start, "tag is not closed, missing "+closer)
		}

		// end of the tag, with or without "-" in front of it
		rest := s.source[s.position:]
		if strings.HasPrefix(rest, closer) {
			s.addToken(closeKind, closer, s.position)
			s.position += 2
			return nil
		}
		if strings.HasPrefix(rest, "-"+closer) {
			s.addToken(closeKind, closer, s.position)
			s.position += 3
			s.trimNextText = true
			return nil
		}

		if err := s.readInsideTag(); err != nil {
			return err
		}
	}
}

// readInsideTag reads one token inside a tag: a name, number, string or operator.
func (s *splitter) readInsideTag() error {
	char := s.source[s.position]
	switch {
	case isLetter(char):
		s.readName()
		return nil
	case isDigit(char):
		s.readNumber()
		return nil
	case char == '"' || char == '\'':
		return s.readString()
	default:
		return s.readOperator()
	}
}

func (s *splitter) readName() {
	start := s.position
	for s.position < len(s.source) && (isLetter(s.source[s.position]) || isDigit(s.source[s.position])) {
		s.position++
	}
	s.addToken(Name, s.source[start:s.position], start)
}

func (s *splitter) readNumber() {
	start := s.position
	s.skipDigits()
	kind := Integer

	// a dot followed by a digit makes it a float, like 3.14.
	// but right after a "." it is an index, like items.0.name,
	// so we keep it an integer there.
	if !s.afterDot() && s.position+1 < len(s.source) && s.source[s.position] == '.' && isDigit(s.source[s.position+1]) {
		s.position++
		s.skipDigits()
		kind = Float
	}
	s.addToken(kind, s.source[start:s.position], start)
}

func (s *splitter) readString() error {
	start := s.position
	quote := s.source[s.position]
	s.position++

	var text strings.Builder
	for s.position < len(s.source) {
		char := s.source[s.position]

		// closing quote ends the string
		if char == quote {
			s.position++
			s.addToken(String, text.String(), start)
			return nil
		}

		// backslash escapes, like \n or \"
		// unknown escapes are kept as they are
		if char == '\\' && s.position+1 < len(s.source) {
			next := s.source[s.position+1]
			switch next {
			case 'n':
				text.WriteByte('\n')
			case 't':
				text.WriteByte('\t')
			case 'r':
				text.WriteByte('\r')
			case '\\', '"', '\'':
				text.WriteByte(next)
			default:
				text.WriteByte('\\')
				text.WriteByte(next)
			}
			s.position += 2
			continue
		}

		text.WriteByte(char)
		s.position++
	}
	return s.errorAt(start, "string is not closed")
}

func (s *splitter) readOperator() error {
	rest := s.source[s.position:]
	for _, operator := range twoCharOperators {
		if strings.HasPrefix(rest, operator) {
			s.addToken(Operator, operator, s.position)
			s.position += 2
			return nil
		}
	}
	if strings.IndexByte(oneCharOperators, rest[0]) >= 0 {
		s.addToken(Operator, rest[:1], s.position)
		s.position++
		return nil
	}
	char, _ := utf8.DecodeRuneInString(rest)
	return s.errorAt(s.position, fmt.Sprintf("unexpected character %q", char))
}

// isRawTag checks if the {% %} tag at start is {% raw %}.
func (s *splitter) isRawTag(start int) bool {
	word, _, _, ok := s.oneWordTag(start)
	return ok && word == "raw"
}

// readRaw keeps everything between {% raw %} and {% endraw %} as plain text.
func (s *splitter) readRaw(start int) error {
	_, bodyStart, trimBody, _ := s.oneWordTag(start)

	// look for the matching {% endraw %}, skipping any other tags
	for i := bodyStart; ; {
		tagAt := strings.Index(s.source[i:], "{%")
		if tagAt < 0 {
			return s.errorAt(start, "raw block is not closed, missing {% endraw %}")
		}
		tagAt += i

		word, end, trimAfter, ok := s.oneWordTag(tagAt)
		if ok && word == "endraw" {
			s.trimNextText = trimBody
			s.addText(s.source[bodyStart:tagAt], bodyStart, s.source[tagAt+2] == '-')
			s.position = end
			s.trimNextText = trimAfter
			return nil
		}
		i = tagAt + 2
	}
}

// oneWordTag reads a {% %} tag that holds one word, like {% raw %} or {%- endraw -%}.
// It returns the word, where the tag ends, and whether the tag ends with "-%}".
func (s *splitter) oneWordTag(start int) (word string, end int, trimAfter, ok bool) {
	closeAt := strings.Index(s.source[start+2:], "%}")
	if closeAt < 0 {
		return "", 0, false, false
	}
	inner := s.source[start+2 : start+2+closeAt]
	trimAfter = strings.HasSuffix(inner, "-")
	inner = strings.TrimSuffix(strings.TrimPrefix(inner, "-"), "-")
	return strings.TrimSpace(inner), start + 2 + closeAt + 2, trimAfter, true
}

func (s *splitter) addToken(kind Kind, value string, offset int) {
	line, column := s.lineAndColumn(offset)
	s.tokens = append(s.tokens, Token{Kind: kind, Value: value, Line: line, Column: column})
}

func (s *splitter) errorAt(offset int, message string) error {
	line, column := s.lineAndColumn(offset)
	return &tree.Error{Position: tree.Position{Line: line, Column: column}, Message: message}
}

// lineAndColumn turns a byte offset into a line and column, both starting at 1.
// The column counts characters, not bytes.
func (s *splitter) lineAndColumn(offset int) (line, column int) {
	// find the line with a quick binary search over the line starts
	line = sort.Search(len(s.lineStarts), func(i int) bool { return s.lineStarts[i] > offset })
	lineStart := s.lineStarts[line-1]

	// Offsets mostly go up, so count on from the last one when it is on the
	// same line. Counting from the start of the line for every token would be
	// very slow for a template that is one long line.
	from, column := lineStart, 1
	if s.lastOffset >= lineStart && s.lastOffset <= offset {
		from, column = s.lastOffset, s.lastColumn
	}
	column += utf8.RuneCountInString(s.source[from:offset])
	s.lastOffset, s.lastColumn = offset, column
	return line, column
}

// afterDot is true when the last token was a "." operator.
func (s *splitter) afterDot() bool {
	count := len(s.tokens)
	return count > 0 && s.tokens[count-1].Kind == Operator && s.tokens[count-1].Value == "."
}

func (s *splitter) skipSpaces() {
	for s.position < len(s.source) && isSpace(s.source[s.position]) {
		s.position++
	}
}

func (s *splitter) skipDigits() {
	for s.position < len(s.source) && isDigit(s.source[s.position]) {
		s.position++
	}
}

func isSpace(char byte) bool { return char == ' ' || char == '\t' || char == '\n' || char == '\r' }
func isDigit(char byte) bool { return char >= '0' && char <= '9' }
func isLetter(char byte) bool {
	return char == '_' || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}
