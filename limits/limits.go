// Package limits keeps untrusted templates in check:
// how long they run, how deep they go and what data they can reach.
package limits

import (
	"errors"
	"fmt"
)

// Sandbox holds the limits for templates you don't trust.
// A limit of 0 means the default, so Sandbox{} is a safe start.
//
// A nil *Sandbox means there is no sandbox. Its methods allow everything.
type Sandbox struct {
	// MaxLoopIterations is how many loop rounds one render can do, in all
	// loops together. Macro calls, blocks, includes and imports count too,
	// because macros can call each other many times without any loop.
	// The default is 10,000.
	MaxLoopIterations int

	// MaxRecursionDepth is how many macro calls, and how many includes or
	// imports, can be inside each other. The default is 50.
	MaxRecursionDepth int

	// MaxOutputBytes is the most text one render can write. It is also the
	// limit for each text or list the template builds on the way, because
	// those can use up memory without being printed. The default is 1 MiB.
	MaxOutputBytes int

	// AllowMethods lets templates call methods on Go values.
	// It is off by default: a method can do anything, like user.Delete().
	AllowMethods bool
}

// WithDefaults fills in the limits that were not given.
func (s Sandbox) WithDefaults() Sandbox {
	if s.MaxLoopIterations <= 0 {
		s.MaxLoopIterations = 10_000
	}
	if s.MaxRecursionDepth <= 0 {
		s.MaxRecursionDepth = 50
	}
	if s.MaxOutputBytes <= 0 {
		s.MaxOutputBytes = 1 << 20
	}
	return s
}

// ErrSandbox matches every error made by the sandbox, with errors.Is.
var ErrSandbox = errors.New("stopped by the sandbox")

// sandboxError is an error that matches ErrSandbox but keeps its own message.
type sandboxError struct{ message string }

func (e *sandboxError) Error() string        { return e.message }
func (e *sandboxError) Is(target error) bool { return target == ErrSandbox }

// CheckIterations gives an error when count is over MaxLoopIterations.
func (s *Sandbox) CheckIterations(count int) error {
	if s == nil || count <= s.MaxLoopIterations {
		return nil
	}
	return &sandboxError{fmt.Sprintf("more than %d loop rounds, macro calls and includes", s.MaxLoopIterations)}
}

// CheckDepth gives an error when depth is over MaxRecursionDepth.
// what names the things inside each other, like "macro calls".
func (s *Sandbox) CheckDepth(depth int, what string) error {
	if s == nil || depth <= s.MaxRecursionDepth {
		return nil
	}
	return &sandboxError{fmt.Sprintf("more than %d %s inside each other", s.MaxRecursionDepth, what)}
}

// CheckOutput gives an error when the output is over MaxOutputBytes.
func (s *Sandbox) CheckOutput(bytes int) error {
	if s == nil || bytes <= s.MaxOutputBytes {
		return nil
	}
	return &sandboxError{fmt.Sprintf("output is more than %d bytes", s.MaxOutputBytes)}
}

// CheckSize gives an error when a text or list the template builds is over
// MaxOutputBytes. Call it before building when the size is easy to work out.
func (s *Sandbox) CheckSize(bytes int) error {
	if s == nil || bytes <= s.MaxOutputBytes {
		return nil
	}
	return &sandboxError{fmt.Sprintf("text or list is more than %d bytes", s.MaxOutputBytes)}
}

// CheckMethod gives an error when methods can't be called.
func (s *Sandbox) CheckMethod(name string) error {
	if s == nil || s.AllowMethods {
		return nil
	}
	return &sandboxError{fmt.Sprintf("method %q can't be called in the sandbox", name)}
}
