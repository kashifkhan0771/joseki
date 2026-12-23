// Package joseki is a Jinja-style template language for Go.
// Templates are read at run time, so they can come from files,
// a database or user input.
//
//	env := joseki.New()
//	page, err := env.FromString("Hello {{ name | upper }}!")
//	text, err := page.RenderString(ctx, map[string]any{"name": "world"})
package joseki

import (
	"errors"
	"fmt"
	"sync"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/filters"
	"github.com/kashifkhan0771/joseki/limits"
	"github.com/kashifkhan0771/joseki/parse"
	"github.com/kashifkhan0771/joseki/tree"
)

// SafeString is text that is already HTML, so it is printed without escaping.
// Go functions and data can use it for HTML they trust.
// Never make one from text a user typed.
type SafeString = escape.SafeString

// EscapeByExtension is a choice for SetAutoescape, and the default.
// It escapes in templates named .html, .htm or .xml,
// and in templates made with FromString.
func EscapeByExtension(name string) bool { return escape.ByExtension(name) }

// EscapeNever is a choice for SetAutoescape that turns escaping off,
// for output that is not HTML.
func EscapeNever(name string) bool { return escape.Never(name) }

// Sandbox holds the limits for templates you don't trust, for SetSandbox.
// A limit of 0 means the default, so Sandbox{} is a safe start.
type Sandbox = limits.Sandbox

// ErrSandbox matches the errors of templates stopped by the sandbox:
//
//	if errors.Is(err, joseki.ErrSandbox) { ... }
var ErrSandbox = limits.ErrSandbox

// Env holds what templates share: filters, tests and global values.
//
// Add filters, tests, globals and the loader before you start rendering.
// Changing them while templates are rendering is not safe.
// Rendering itself is safe from many goroutines at once.
type Env struct {
	filters map[string]filters.Filter
	tests   map[string]filters.Test
	globals map[string]any
	loader  Loader

	// escapes says if a template escapes what it prints, by its name
	escapes func(name string) bool

	// strict makes using a missing value an error
	strict bool

	// sandbox holds the limits, nil when there are none
	sandbox *limits.Sandbox

	// templates already loaded by Get, by name.
	// The lock guards the map, because Get can run from many goroutines.
	cacheLock sync.Mutex
	cache     map[string]*Template
}

// New makes an Env with all built-in filters and tests.
func New() *Env {
	return &Env{
		filters: filters.Builtin(),
		tests:   filters.BuiltinTests(),
		globals: map[string]any{},
		escapes: escape.ByExtension,
		cache:   map[string]*Template{},
	}
}

// SetLoader sets where Get reads templates from, like DirLoader("templates").
// Templates kept from the old loader are dropped.
func (env *Env) SetLoader(loader Loader) {
	env.cacheLock.Lock()
	defer env.cacheLock.Unlock()
	env.loader = loader
	clear(env.cache)
}

// SetAutoescape picks which templates escape the values they print, so that
// text from a user can't add HTML to the page.
//
// escapes gets the name of a template, empty for one made with FromString,
// and says if it should escape. Use EscapeByExtension, EscapeNever,
// or your own function.
func (env *Env) SetAutoescape(escapes func(name string) bool) {
	env.escapes = escapes
}

// SetStrict makes using a missing value an error, instead of empty text.
// It catches misspelled names. A template can still ask about a value that
// may be missing, with "is defined", "is undefined" or the default filter.
func (env *Env) SetStrict(strict bool) {
	env.strict = strict
}

// SetSandbox puts limits on every template of this Env, for templates that
// come from people you don't trust. Going over a limit is an error.
//
// It does not limit time. Pass Render a ctx with a timeout for that.
// Functions, filters and data you add are yours: the sandbox does not limit
// what they do. Any name the loader can load can be included.
func (env *Env) SetSandbox(sandbox Sandbox) {
	sandbox = sandbox.WithDefaults()
	env.sandbox = &sandbox
}

// Get loads the template with this name, parses it and keeps it,
// so later calls with the same name return the same template.
// A template that fails to load or parse is not kept.
func (env *Env) Get(name string) (*Template, error) {
	loaded, err := env.load(name)
	var templateError *tree.Error
	if errors.As(err, &templateError) {
		return nil, env.toError(&Template{name: name}, err)
	}
	if err != nil {
		return nil, fmt.Errorf("joseki: %w", err)
	}
	return loaded, nil
}

// load does the work of Get. Its errors are not wrapped yet,
// so {% include %} and {% extends %} can use them inside another template's error.
func (env *Env) load(name string) (*Template, error) {
	env.cacheLock.Lock()
	cached, found := env.cache[name]
	env.cacheLock.Unlock()
	if found {
		return cached, nil
	}

	// load and parse without holding the lock, so a slow loader
	// does not block Get for other templates
	if env.loader == nil {
		return nil, fmt.Errorf("can't load %q: no loader set", name)
	}
	source, err := env.loader.Load(name)
	if err != nil {
		return nil, fmt.Errorf("load %q: %w", name, err)
	}
	parsed, err := parse.Template(source)
	if err != nil {
		var templateError *tree.Error
		if errors.As(err, &templateError) {
			templateError.File, templateError.Source = name, source
		}
		return nil, err
	}
	loaded := &Template{env: env, name: name, source: source, parsed: parsed}

	// two goroutines may load the same name at once;
	// keep whichever finished first so every caller gets the same template
	env.cacheLock.Lock()
	defer env.cacheLock.Unlock()
	if cached, found := env.cache[name]; found {
		return cached, nil
	}
	env.cache[name] = loaded
	return loaded, nil
}

// AddFilter adds a filter, or replaces one with the same name.
//
// function is a plain Go function. The value before the "|" is its first
// argument, and the template's arguments follow:
//
//	env.AddFilter("repeat", strings.Repeat)  // {{ "ab" | repeat(3) }} gives "ababab"
//
// It must return one value, or a value and an error.
// AddFilter panics if function is not a function of that shape,
// because that is a mistake in the program, not in a template.
func (env *Env) AddFilter(name string, function any) {
	filter, err := filters.MakeFilter(function)
	if err != nil {
		panic(fmt.Sprintf("joseki: AddFilter %q: %v", name, err))
	}
	env.filters[name] = filter
}

// AddTest adds a test, used like {% if x is name %}.
// It works like AddFilter, but the function must return a bool.
func (env *Env) AddTest(name string, function any) {
	test, err := filters.MakeTest(function)
	if err != nil {
		panic(fmt.Sprintf("joseki: AddTest %q: %v", name, err))
	}
	env.tests[name] = test
}

// AddGlobal adds a value every template can use, like a site name or a function.
// Data passed to Render wins over a global with the same name.
func (env *Env) AddGlobal(name string, value any) {
	env.globals[name] = value
}

// loadParsed loads a template for {% include %} and {% extends %}.
func (env *Env) loadParsed(name string) (*tree.Template, error) {
	loaded, err := env.load(name)
	if err != nil {
		return nil, err
	}
	return loaded.parsed, nil
}

// FromString reads a template from a string.
func (env *Env) FromString(source string) (*Template, error) {
	page := &Template{env: env, source: source}
	parsed, err := parse.Template(source)
	if err != nil {
		return nil, env.toError(page, err)
	}
	page.parsed = parsed
	return page, nil
}
