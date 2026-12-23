// Package lua lets you write filters, tests and globals for Joseki in Lua,
// so they can be added and changed without building the program again.
//
//	filters.shout = function(text, mark)
//	  return text:upper() .. (mark or "!")
//	end
//	tests.short = function(text) return #text < 4 end
//	globals.greet = function(name) return "Hi " .. name end
//
// Scripts can't reach files, the network or the program, and can use only so
// much time and memory. This package is its own Go module, so programs that
// don't use Lua don't get its dependencies.
//
// This file has the public parts and runs the functions.
// meter.go counts what a script uses, rewrite.go makes sure nothing goes
// around the meter, library.go and pattern.go have the functions scripts can
// call, and convert.go turns Go values into Lua ones and back.
package lua

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kashifkhan0771/joseki"
	"github.com/kashifkhan0771/joseki/value"
	glua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

// ErrLimit matches the errors of scripts stopped by a limit, with errors.Is.
var ErrLimit = errors.New("script stopped by a limit")

// Options are the limits for one call of a Lua function. A limit of 0 means
// the default, so Options{} is a safe start.
type Options struct {
	// MaxInstructions is how many steps a call can take. The default is 1,000,000.
	MaxInstructions int

	// MaxMemoryBytes is about how much memory a call can ask for in total,
	// also when it no longer uses all of it. The default is 64 MiB.
	MaxMemoryBytes int

	// Timeout is how long a call can run. The default is one second.
	Timeout time.Duration

	// AllowMethods lets scripts read methods of Go values, like user.FullName.
	// It is off by default: a method can do anything. In a Joseki sandbox
	// that does not allow methods, filters and tests can't use them either.
	AllowMethods bool
}

func (o Options) withDefaults() Options {
	if o.MaxInstructions <= 0 {
		o.MaxInstructions = 1_000_000
	}
	if o.MaxMemoryBytes <= 0 {
		o.MaxMemoryBytes = 64 << 20
	}
	if o.Timeout <= 0 {
		o.Timeout = time.Second
	}
	return o
}

// Script is a loaded Lua script. It is safe to use from many goroutines.
//
// Each call may run in another copy of the script, so don't keep values in
// Lua variables from one call to the next.
type Script struct {
	name    string
	options Options
	program atomic.Pointer[program]
}

// maxSourceBytes is the longest script. A longer one is surely a mistake.
const maxSourceBytes = 1 << 20

// New loads a script. name is used in errors, like "filters.lua".
// The script runs once now, so mistakes in it show up here.
func New(name, source string, options Options) (*Script, error) {
	script := &Script{name: name, options: options.withDefaults()}
	if err := script.Reload(source); err != nil {
		return nil, err
	}
	return script, nil
}

// Reload swaps in new source while templates may be rendering. Calls that are
// already running finish with the old one. When it returns an error, the old
// source stays in use.
//
// Functions already added to an Env use the new source from now on. Names
// that are new in it, and globals that are not functions, need AddTo again.
func (s *Script) Reload(source string) error {
	if len(source) > maxSourceBytes {
		return fmt.Errorf("lua: %s is longer than %d bytes", s.name, maxSourceBytes)
	}
	code, err := compile(s.name, source)
	if err != nil {
		return fmt.Errorf("lua: %s: %w", s.name, err)
	}

	loaded := &program{code: code, options: s.options}
	first, err := loaded.newState()
	if err != nil {
		return fmt.Errorf("lua: %w", err)
	}
	loaded.states.Put(first)
	loaded.filters, loaded.tests = first.names(filterKind), first.names(testKind)
	loaded.globals = first.names(globalKind)
	if loaded.values, err = first.globalValues(); err != nil {
		return fmt.Errorf("lua: %s: %w", s.name, err)
	}
	s.program.Store(loaded)
	return nil
}

// compile turns source into code that is ready to run, with our own checks in it.
func compile(name, source string) (code *glua.FunctionProto, err error) {
	// the Lua compiler panics on some mistakes, and a bad script must not
	// stop the program
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("can't compile: %v", recovered)
		}
	}()
	chunk, err := parse.Parse(strings.NewReader(source), name)
	if err != nil {
		return nil, err
	}
	if chunk, err = rewrite(chunk); err != nil {
		return nil, err
	}
	return glua.Compile(chunk, name)
}

// AddTo adds the filters, tests and globals of the script to env.
// Like the other Add methods, call it before you start rendering.
func (s *Script) AddTo(env *joseki.Env) {
	loaded := s.program.Load()
	for _, name := range loaded.filters {
		env.AddFilter(name, func(input any, arguments value.Arguments) (any, error) {
			return s.callWith(filterKind, name, input, arguments)
		})
	}
	for _, name := range loaded.tests {
		env.AddTest(name, func(input any, arguments value.Arguments) (bool, error) {
			result, err := s.callWith(testKind, name, input, arguments)
			passed, _ := result.(bool)
			return passed, err
		})
	}
	for _, name := range loaded.globals {
		env.AddGlobal(name, func(arguments ...any) (any, error) {
			return s.call(globalKind, name, arguments, s.options.AllowMethods)
		})
	}
	for name, found := range loaded.values {
		env.AddGlobal(name, found)
	}
}

// callWith calls a filter or test.
func (s *Script) callWith(kind, name string, input any, arguments value.Arguments) (any, error) {
	if len(arguments.Named) > 0 {
		return nil, errors.New("named arguments don't work with Lua functions")
	}
	allowMethods := s.options.AllowMethods && arguments.Sandbox.CheckMethod(name) == nil
	return s.call(kind, name, append([]any{input}, arguments.Positional...), allowMethods)
}

func (s *Script) call(kind, name string, arguments []any, allowMethods bool) (any, error) {
	loaded := s.program.Load()
	state, err := loaded.take()
	if err != nil {
		return nil, err
	}
	result, err := state.call(kind, name, arguments, allowMethods)
	if err != nil {
		// the call may have stopped halfway, so don't use this state again
		return nil, err
	}
	loaded.giveBack(state)
	return result, nil
}

// The tables a script fills in.
const (
	filterKind = "filters"
	testKind   = "tests"
	globalKind = "globals"
)

// program is one version of a script.
type program struct {
	code    *glua.FunctionProto
	options Options

	// names of the functions it has, and the globals that are not functions
	filters, tests, globals []string
	values                  map[string]any

	// states are free copies of the script. A Lua state can run only one
	// call at a time, and making one takes far longer than a call.
	states sync.Pool
}

func (p *program) take() (*state, error) {
	if free, ok := p.states.Get().(*state); ok {
		return free, nil
	}
	return p.newState()
}

// giveBack makes a state free for the next call. A script can save things in
// its variables, and that memory is never freed while the state lives. So a
// state that has asked for a lot in all its calls together is dropped.
func (p *program) giveBack(s *state) {
	s.used += s.meter.bytes
	if s.used <= p.options.MaxMemoryBytes {
		p.states.Put(s)
	}
}

// state is one copy of a script, ready to run its functions.
type state struct {
	lua       *glua.LState
	meter     *meter
	functions map[string]map[string]*glua.LFunction // by kind, then by name
	globals   *glua.LTable
	goValues  *glua.LTable // the metatable for Go values in Lua

	allowMethods bool // for the call that runs now
	used         int  // bytes asked for in the calls before
}

// newState runs the script in a new Lua state and finds its functions.
func (p *program) newState() (*state, error) {
	s := &state{
		lua: glua.NewState(glua.Options{
			SkipOpenLibs:        true,
			CallStackSize:       200, // functions inside each other
			RegistrySize:        1024,
			RegistryGrowStep:    1024,
			RegistryMaxSize:     64 * 1024, // values in all running functions together
			MinimizeStackMemory: true,
		}),
		meter:     &meter{options: p.options},
		functions: map[string]map[string]*glua.LFunction{},
	}
	s.lua.SetContext(s.meter)
	s.openLibraries()
	tables := map[string]*glua.LTable{}
	for _, kind := range []string{filterKind, testKind, globalKind} {
		tables[kind] = s.lua.NewTable()
		s.lua.SetGlobal(kind, tables[kind])
	}

	if _, err := s.run(s.lua.NewFunctionFromProto(p.code), nil); err != nil {
		return nil, err
	}

	for kind, table := range tables {
		functions := map[string]*glua.LFunction{}
		table.ForEach(func(key, item glua.LValue) {
			if function, ok := item.(*glua.LFunction); ok {
				functions[key.String()] = function
			}
		})
		s.functions[kind] = functions
	}
	s.globals = tables[globalKind]
	return s, nil
}

// names lists the functions of one kind, in order.
func (s *state) names(kind string) []string {
	var names []string
	for name := range s.functions[kind] {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// globalValues gives the globals that are not functions, as Go values.
func (s *state) globalValues() (map[string]any, error) {
	values := map[string]any{}
	var failed error
	s.globals.ForEach(func(key, item glua.LValue) {
		if _, isFunction := item.(*glua.LFunction); isFunction || failed != nil {
			return
		}
		found, err := s.toGo(item, 0)
		if err != nil {
			failed = fmt.Errorf("globals.%s: %w", key, err)
		}
		values[key.String()] = found
	})
	return values, failed
}

// call runs one function of the script with Go values.
// A test gives a bool, and the others any value.
func (s *state) call(kind, name string, arguments []any, allowMethods bool) (any, error) {
	function, found := s.functions[kind][name]
	if !found {
		return nil, fmt.Errorf("the Lua script no longer has %s.%s", kind, name)
	}
	s.meter.start()
	s.allowMethods = allowMethods

	inputs := make([]glua.LValue, len(arguments))
	for i, argument := range arguments {
		var err error
		if inputs[i], err = s.toLua(argument, 0); err != nil {
			return nil, err
		}
	}
	output, err := s.run(function, inputs)
	if err != nil {
		return nil, err
	}
	if kind == testKind {
		return glua.LVAsBool(output), nil
	}
	return s.toGo(output, 0)
}

// run calls a Lua function and gives its first result.
func (s *state) run(function *glua.LFunction, inputs []glua.LValue) (glua.LValue, error) {
	if s.meter.deadline.IsZero() {
		s.meter.start()
	}
	err := s.lua.CallByParam(glua.P{Fn: function, NRet: 1, Protect: true}, inputs...)
	if s.meter.failed != nil {
		return nil, s.meter.failed
	}
	var luaError *glua.ApiError
	if errors.As(err, &luaError) {
		// only the message: the rest is a stack trace of several lines
		return nil, errors.New(luaError.Object.String())
	}
	if err != nil {
		return nil, err
	}
	output := s.lua.Get(-1)
	s.lua.Pop(1)
	return output, nil
}
