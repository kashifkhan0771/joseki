package joseki

import (
	"errors"
	"fmt"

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
	Err     error
}

func (e *Error) Error() string {
	place := fmt.Sprintf("line %d, column %d", e.Line, e.Column)
	if e.File != "" {
		place = e.File + ", " + place
	}
	return place + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// toError turns an error from inside the template into an *Error.
// file is the template's name. It is used unless the error already names
// its own file, like a problem inside an included template.
// Other errors, like a failed write or a cancelled context, are returned as they are.
func toError(file string, err error) error {
	var templateError *tree.Error
	if !errors.As(err, &templateError) {
		return err
	}
	if templateError.File != "" {
		file = templateError.File
	}
	return &Error{
		File:    file,
		Line:    templateError.Line,
		Column:  templateError.Column,
		Message: templateError.Message,
		Err:     templateError.Err,
	}
}
