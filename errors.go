package joseki

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/kashifkhan0771/joseki/tree"
)

// Error is a problem in a template, with where it is.
// Err holds the first error when there is one, like an error from a Go function,
// so errors.Is and errors.As work through it.
type Error struct {
	File    string // template name, empty for templates made with FromString
	Line    int
	Column  int
	Message string
	Snippet string // the line with the problem, and a ^ under the exact place
	Err     error
}

// Error gives the place and the message, with the snippet on the lines below:
//
//	page.html, line 2, column 8: unknown filter "nope"
//	  2 | {{ x | nope }}
//	    |        ^
func (e *Error) Error() string {
	place := fmt.Sprintf("line %d, column %d", e.Line, e.Column)
	if e.File != "" {
		place = e.File + ", " + place
	}
	text := place + ": " + e.Message
	if e.Snippet != "" {
		text += "\n" + e.Snippet
	}
	return text
}

func (e *Error) Unwrap() error { return e.Err }

// toError turns an error from inside the template into an *Error.
// page is the template that was rendered or parsed. The problem is in there,
// unless the error names its own file, like one that page includes.
// Other errors, like a failed write or a cancelled context, are returned as they are.
func (env *Env) toError(page *Template, err error) error {
	var templateError *tree.Error
	if !errors.As(err, &templateError) {
		return err
	}
	file, source := page.name, page.source
	if templateError.File != "" && templateError.File != page.name {
		file, source = templateError.File, env.cachedSource(templateError.File)
	}
	if templateError.Source != "" {
		source = templateError.Source
	}
	return &Error{
		File:    file,
		Line:    templateError.Line,
		Column:  templateError.Column,
		Message: templateError.Message,
		Snippet: snippet(source, templateError.Line, templateError.Column),
		Err:     templateError.Err,
	}
}

// cachedSource gives the text of a template that was loaded before,
// or empty text if we don't have it.
func (env *Env) cachedSource(name string) string {
	env.cacheLock.Lock()
	defer env.cacheLock.Unlock()
	if cached, found := env.cache[name]; found {
		return cached.source
	}
	return ""
}

// maxSnippetWidth is the most characters of a line a snippet shows.
// Some templates are one very long line.
const maxSnippetWidth = 80

// snippet shows one line of the source, with a ^ under the column.
func snippet(source string, line, column int) string {
	lines := strings.Split(source, "\n")
	if source == "" || line > len(lines) {
		return ""
	}

	// Show tabs and other control characters as one space each, so the ^ lines
	// up, and a template can't send control codes to someone's terminal.
	characters := []rune(strings.TrimSuffix(lines[line-1], "\r"))
	for i, character := range characters {
		if unicode.IsControl(character) {
			characters[i] = ' '
		}
	}

	// cut a long line down to the part around the column
	before, after := "", ""
	offset := column - 1
	if len(characters) > maxSnippetWidth {
		start := min(max(offset-maxSnippetWidth/2, 0), len(characters)-maxSnippetWidth)
		end := start + maxSnippetWidth
		if start > 0 {
			before = "..."
		}
		if end < len(characters) {
			after = "..."
		}
		characters = characters[start:end]
		offset += len(before) - start
	}

	number := fmt.Sprint(line)
	return fmt.Sprintf("  %s | %s%s%s\n  %s | %s^",
		number, before, string(characters), after,
		strings.Repeat(" ", len(number)), strings.Repeat(" ", offset))
}
