package lua

import (
	"fmt"
	"time"
)

// meter counts what one call uses, and stops it when that is too much.
//
// It is also the context of the Lua state. Lua asks the context if it is done
// before every instruction, so counting in Done counts the instructions.
// Once a limit is passed, every next instruction fails too, so a script can't
// catch the error with pcall and go on.
type meter struct {
	options  Options
	steps    int
	bytes    int
	deadline time.Time
	failed   error // the limit that was passed, nil while all is well
}

// limitError is an error that matches ErrLimit but keeps its own message.
type limitError struct{ message string }

func (e *limitError) Error() string        { return e.message }
func (e *limitError) Is(target error) bool { return target == ErrLimit }

// start gets the meter ready for a new call.
func (m *meter) start() {
	m.steps, m.bytes, m.failed = 0, 0, nil
	m.deadline = time.Now().Add(m.options.Timeout)
}

// step counts one step of work.
func (m *meter) step() error {
	m.steps++
	switch {
	case m.failed != nil:
	case m.steps > m.options.MaxInstructions:
		m.failed = &limitError{fmt.Sprintf("Lua function takes more than %d steps", m.options.MaxInstructions)}
	case m.steps%64 == 0 && time.Now().After(m.deadline):
		// asking for the time is slow, so not at every step
		m.failed = &limitError{fmt.Sprintf("Lua function runs longer than %v", m.options.Timeout)}
	}
	return m.failed
}

// allocate counts memory. Call it before asking for the memory.
func (m *meter) allocate(bytes int) error {
	if m.failed == nil {
		// compare this way around, because the sum could be too big for a number
		if bytes < 0 || bytes > m.options.MaxMemoryBytes-m.bytes {
			m.failed = &limitError{fmt.Sprintf("Lua function uses more than %d bytes of memory", m.options.MaxMemoryBytes)}
		} else {
			m.bytes += bytes
		}
	}
	return m.failed
}

var closed = func() chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}()

// These methods make the meter a context.Context.

func (m *meter) Done() <-chan struct{} {
	if m.step() != nil {
		return closed
	}
	return nil // never ready
}

func (m *meter) Err() error                  { return m.failed }
func (m *meter) Deadline() (time.Time, bool) { return m.deadline, true }
func (m *meter) Value(any) any               { return nil }
