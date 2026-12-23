package lua

import (
	"strings"

	glua "github.com/yuin/gopher-lua"
)

// Lua patterns, like "%a+". This does the same as the C code of Lua 5.1.
//
// We have our own because a short pattern can take years on a short text, like
// ".-.-.-.-.-x". The Lua library runs a whole match as one instruction, so
// nothing could stop it. Here every try is a step for the meter.

const (
	maxCaptures = 32

	// maxMatchDepth is how many parts of a pattern can wait for each other.
	maxMatchDepth = 200

	captureOpen     = -1 // a "(" without its ")" yet
	capturePosition = -2 // a "()", which gives a position and not a text
)

type matcher struct {
	state    *state
	source   string
	pattern  string
	captures []capture
	depth    int
}

type capture struct {
	start  int
	length int
}

func (m *matcher) fail(message string) {
	m.state.lua.RaiseError("bad pattern: %s", message)
}

// match tries to match the pattern from p on, with the source from s on.
// It returns where the match ends, or -1.
func (m *matcher) match(s, p int) int {
	m.depth++
	defer func() { m.depth-- }()
	if m.depth > maxMatchDepth {
		m.fail("too complex")
	}

	for {
		m.state.step()
		if p == len(m.pattern) {
			return s
		}
		switch m.pattern[p] {
		case '(':
			if p+1 < len(m.pattern) && m.pattern[p+1] == ')' {
				return m.startCapture(s, p+2, capturePosition)
			}
			return m.startCapture(s, p+1, captureOpen)
		case ')':
			return m.endCapture(s, p+1)
		case '$':
			if p+1 == len(m.pattern) {
				if s == len(m.source) {
					return s
				}
				return -1
			}
		case '%':
			if p+1 == len(m.pattern) {
				m.fail("ends with %")
			}
			switch next := m.pattern[p+1]; {
			case next == 'b':
				if s = m.matchBalanced(s, p+2); s < 0 {
					return -1
				}
				p += 4
				continue
			case next == 'f':
				p += 2
				if p >= len(m.pattern) || m.pattern[p] != '[' {
					m.fail("missing [ after %f")
				}
				end := m.classEnd(p)
				var before, after byte
				if s > 0 {
					before = m.source[s-1]
				}
				if s < len(m.source) {
					after = m.source[s]
				}
				if m.inSet(before, p, end-1) || !m.inSet(after, p, end-1) {
					return -1
				}
				p = end
				continue
			case next >= '0' && next <= '9':
				if s = m.matchCapture(s, next); s < 0 {
					return -1
				}
				p += 2
				continue
			}
		}

		end := m.classEnd(p)
		matches := s < len(m.source) && m.matchOne(m.source[s], p, end)
		var suffix byte
		if end < len(m.pattern) {
			suffix = m.pattern[end]
		}
		switch suffix {
		case '?':
			if matches {
				if result := m.match(s+1, end+1); result >= 0 {
					return result
				}
			}
			p = end + 1
		case '+':
			if !matches {
				return -1
			}
			return m.matchMost(s+1, p, end)
		case '*':
			return m.matchMost(s, p, end)
		case '-':
			return m.matchLeast(s, p, end)
		default:
			if !matches {
				return -1
			}
			s++
			p = end
		}
	}
}

// matchMost handles * and +: as many as possible, then fewer.
func (m *matcher) matchMost(s, p, end int) int {
	count := 0
	for s+count < len(m.source) && m.matchOne(m.source[s+count], p, end) {
		m.state.step()
		count++
	}
	for ; count >= 0; count-- {
		if result := m.match(s+count, end+1); result >= 0 {
			return result
		}
	}
	return -1
}

// matchLeast handles "-": as few as possible, then more.
func (m *matcher) matchLeast(s, p, end int) int {
	for {
		if result := m.match(s, end+1); result >= 0 {
			return result
		}
		if s >= len(m.source) || !m.matchOne(m.source[s], p, end) {
			return -1
		}
		s++
	}
}

func (m *matcher) startCapture(s, p, length int) int {
	if len(m.captures) >= maxCaptures {
		m.fail("too many captures")
	}
	m.captures = append(m.captures, capture{start: s, length: length})
	result := m.match(s, p)
	if result < 0 {
		m.captures = m.captures[:len(m.captures)-1]
	}
	return result
}

func (m *matcher) endCapture(s, p int) int {
	open := len(m.captures) - 1
	for open >= 0 && m.captures[open].length != captureOpen {
		open--
	}
	if open < 0 {
		m.fail(") without a (")
	}
	m.captures[open].length = s - m.captures[open].start
	result := m.match(s, p)
	if result < 0 {
		m.captures[open].length = captureOpen
	}
	return result
}

// matchBalanced handles %bxy, like %b() for text in balanced brackets.
func (m *matcher) matchBalanced(s, p int) int {
	if p+1 >= len(m.pattern) {
		m.fail("%b needs two characters")
	}
	if s >= len(m.source) || m.source[s] != m.pattern[p] {
		return -1
	}
	open, shut := m.pattern[p], m.pattern[p+1]
	inside := 1
	for i := s + 1; i < len(m.source); i++ {
		m.state.step()
		// shut comes first: in %bxx both are the same, and then it must close
		switch m.source[i] {
		case shut:
			if inside--; inside == 0 {
				return i + 1
			}
		case open:
			inside++
		}
	}
	return -1
}

// matchCapture handles %1, the same text as an earlier capture.
func (m *matcher) matchCapture(s int, digit byte) int {
	index := int(digit - '1')
	if index < 0 || index >= len(m.captures) || m.captures[index].length == captureOpen {
		m.fail("no such capture")
	}
	found := m.captures[index]
	if found.length == capturePosition {
		return -1
	}
	text := m.source[found.start : found.start+found.length]
	if !strings.HasPrefix(m.source[s:], text) {
		return -1
	}
	return s + len(text)
}

// classEnd gives the end of the one character class that starts at p.
func (m *matcher) classEnd(p int) int {
	first := m.pattern[p]
	p++
	switch first {
	case '%':
		if p >= len(m.pattern) {
			m.fail("ends with %")
		}
		return p + 1
	case '[':
		if p < len(m.pattern) && m.pattern[p] == '^' {
			p++
		}
		// a ] in the first place is a normal character
		for start := p; p == start || p >= len(m.pattern) || m.pattern[p] != ']'; {
			if p >= len(m.pattern) {
				m.fail("missing ]")
			}
			if m.pattern[p] == '%' {
				p++
			}
			p++
		}
		return p + 1
	}
	return p
}

// matchOne says if a character matches the class from p to end.
func (m *matcher) matchOne(character byte, p, end int) bool {
	switch m.pattern[p] {
	case '.':
		return true
	case '%':
		return inClass(character, m.pattern[p+1])
	case '[':
		return m.inSet(character, p, end-1)
	}
	return m.pattern[p] == character
}

// inSet says if a character is in the set [...]. p is at its [ and last at its ].
func (m *matcher) inSet(character byte, p, last int) bool {
	found := true
	if m.pattern[p+1] == '^' {
		found = false
		p++
	}
	for p++; p < last; p++ {
		switch {
		case m.pattern[p] == '%':
			p++
			if inClass(character, m.pattern[p]) {
				return found
			}
		case p+2 < last && m.pattern[p+1] == '-':
			if m.pattern[p] <= character && character <= m.pattern[p+2] {
				return found
			}
			p += 2
		case m.pattern[p] == character:
			return found
		}
	}
	return !found
}

// inClass handles %a, %d and the others. An upper case letter means the opposite.
func inClass(character, class byte) bool {
	isLower := character >= 'a' && character <= 'z'
	isUpper := character >= 'A' && character <= 'Z'
	isDigit := character >= '0' && character <= '9'
	isPrinted := character > ' ' && character < 127
	var found bool
	switch class | 0x20 {
	case 'a':
		found = isLower || isUpper
	case 'c':
		found = character < 32 || character == 127
	case 'd':
		found = isDigit
	case 'l':
		found = isLower
	case 'p':
		found = isPrinted && !isLower && !isUpper && !isDigit
	case 's':
		found = character == ' ' || (character >= '\t' && character <= '\r')
	case 'u':
		found = isUpper
	case 'w':
		found = isLower || isUpper || isDigit
	case 'x':
		found = isDigit || (character|0x20 >= 'a' && character|0x20 <= 'f')
	case 'z':
		found = character == 0
	default:
		return class == character
	}
	if class >= 'a' && class <= 'z' {
		return found
	}
	if class >= 'A' && class <= 'Z' {
		return !found
	}
	return class == character
}

// search finds the first match from start on.
func (m *matcher) search(start int) (from, to int, found bool) {
	anchored := strings.HasPrefix(m.pattern, "^")
	p := 0
	if anchored {
		p = 1
	}
	for s := start; s <= len(m.source); s++ {
		m.captures = m.captures[:0]
		if end := m.match(s, p); end >= 0 {
			return s, end, true
		}
		if anchored {
			break
		}
	}
	return 0, 0, false
}

// value gives a capture as a Lua value.
func (m *matcher) value(index int) glua.LValue {
	found := m.captures[index]
	switch found.length {
	case capturePosition:
		return glua.LNumber(found.start + 1)
	case captureOpen:
		m.fail("( without a )")
	}
	return glua.LString(m.source[found.start : found.start+found.length])
}

// results gives all captures, or the whole match when the pattern has none.
func (m *matcher) results(from, to int) []glua.LValue {
	if len(m.captures) == 0 {
		return []glua.LValue{glua.LString(m.source[from:to])}
	}
	values := make([]glua.LValue, len(m.captures))
	for i := range m.captures {
		values[i] = m.value(i)
	}
	return values
}

// startPosition reads the optional start argument, which can count from the end.
func startPosition(l *glua.LState, argument, length int) int {
	start := l.OptInt(argument, 1)
	if start < 0 {
		start = max(start+length+1, 1)
	}
	return max(start, 1) - 1
}

func push(l *glua.LState, values ...glua.LValue) int {
	for _, found := range values {
		l.Push(found)
	}
	return len(values)
}

// find is string.find(text, pattern, start, plain).
func (s *state) find(l *glua.LState) int {
	text, pattern := l.CheckString(1), l.CheckString(2)
	start := startPosition(l, 3, len(text))
	if start > len(text) {
		return push(l, glua.LNil)
	}
	if l.ToBool(4) || !strings.ContainsAny(pattern, "^$*+?.([%-") {
		index := strings.Index(text[start:], pattern)
		if index < 0 {
			return push(l, glua.LNil)
		}
		return push(l, glua.LNumber(start+index+1), glua.LNumber(start+index+len(pattern)))
	}
	m := &matcher{state: s, source: text, pattern: pattern}
	from, to, found := m.search(start)
	if !found {
		return push(l, glua.LNil)
	}
	count := push(l, glua.LNumber(from+1), glua.LNumber(to))
	if len(m.captures) == 0 {
		return count
	}
	return count + push(l, m.results(from, to)...)
}

// match is string.match(text, pattern, start).
func (s *state) match(l *glua.LState) int {
	m := &matcher{state: s, source: l.CheckString(1), pattern: l.CheckString(2)}
	from, to, found := m.search(startPosition(l, 3, len(m.source)))
	if !found {
		return push(l, glua.LNil)
	}
	return push(l, m.results(from, to)...)
}

// gmatch is string.gmatch(text, pattern), for loops over all matches.
func (s *state) gmatch(l *glua.LState) int {
	m := &matcher{state: s, source: l.CheckString(1), pattern: l.CheckString(2)}
	next := 0
	l.Push(l.NewFunction(func(l *glua.LState) int {
		from, to, found := m.search(next)
		if !found {
			next = len(m.source) + 1
			return push(l, glua.LNil)
		}
		next = to
		if to == from {
			next++ // an empty match, so step over one character
		}
		return push(l, m.results(from, to)...)
	}))
	return 1
}

// gsub is string.gsub(text, pattern, replacement, count).
// The replacement is text, a table to look matches up in, or a function.
func (s *state) gsub(l *glua.LState) int {
	m := &matcher{state: s, source: l.CheckString(1), pattern: l.CheckString(2)}
	replacement := l.CheckAny(3)
	switch replacement.Type() {
	case glua.LTString, glua.LTNumber, glua.LTTable, glua.LTFunction:
	default:
		l.RaiseError("string.gsub needs text, a table or a function to replace with, got %s", replacement.Type())
	}
	limit := l.OptInt(4, len(m.source)+1)
	anchored := strings.HasPrefix(m.pattern, "^")

	var result strings.Builder
	add := func(text string) {
		s.allocate(len(text))
		result.WriteString(text)
	}
	position, count := 0, 0
	for count < limit && position <= len(m.source) {
		from, to, found := m.search(position)
		if !found {
			break
		}
		count++
		add(m.source[position:from])
		add(s.replaceOne(l, m, replacement, from, to))
		position = to
		if to == from {
			// an empty match, so copy one character and go on after it
			if from < len(m.source) {
				add(m.source[from : from+1])
			}
			position++
		}
		if anchored {
			break
		}
	}
	if position < len(m.source) {
		add(m.source[position:])
	}
	return push(l, glua.LString(result.String()), glua.LNumber(count))
}

// replaceOne gives the new text for one match.
func (s *state) replaceOne(l *glua.LState, m *matcher, replacement glua.LValue, from, to int) string {
	matched := m.source[from:to]
	var found glua.LValue
	switch replacement := replacement.(type) {
	case *glua.LTable:
		found = l.GetTable(replacement, m.results(from, to)[0])
	case *glua.LFunction:
		l.Push(replacement)
		count := push(l, m.results(from, to)...)
		l.Call(count, 1)
		found = l.Get(-1)
		l.Pop(1)
	default:
		return s.fillCaptures(m, glua.LVAsString(replacement), matched)
	}

	// nil and false mean: keep the match
	if glua.LVIsFalse(found) {
		return matched
	}
	if !glua.LVCanConvToString(found) {
		l.RaiseError("can't replace with a %s", found.Type())
	}
	return glua.LVAsString(found)
}

// fillCaptures puts captures in the replacement text: %1 to %9, and %0 for the whole match.
func (s *state) fillCaptures(m *matcher, replacement, matched string) string {
	if !strings.Contains(replacement, "%") {
		return replacement
	}
	var result strings.Builder
	for i := 0; i < len(replacement); i++ {
		character := replacement[i]
		if character != '%' {
			result.WriteByte(character)
			continue
		}
		i++
		if i == len(replacement) {
			m.fail("the replacement ends with %")
		}
		switch digit := replacement[i]; {
		case digit == '0' || (digit == '1' && len(m.captures) == 0):
			s.allocate(len(matched))
			result.WriteString(matched)
		case digit >= '1' && digit <= '9':
			index := int(digit - '1')
			if index >= len(m.captures) {
				m.fail("no such capture in the replacement")
			}
			text := glua.LVAsString(m.value(index))
			s.allocate(len(text))
			result.WriteString(text)
		default:
			result.WriteByte(digit)
		}
	}
	return result.String()
}
