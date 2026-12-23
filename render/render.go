// Package render walks the template tree and writes the output,
// using the Go data passed in.
//
// This file renders the template body: text, {{ }}, if, for, set, include
// and autoescape.
// inherit.go handles extends, block and super().
// macro.go handles macro, import and from.
// expression.go works out values, and operators.go does the math.
package render

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/filters"
	"github.com/kashifkhan0771/joseki/limits"
	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// Settings are the shared things a template can use besides its data.
type Settings struct {
	Filters map[string]filters.Filter
	Tests   map[string]filters.Test
	Globals map[string]any

	// Escapes says if the template with this name escapes what it prints.
	Escapes func(name string) bool

	// Strict makes using a missing value an error.
	Strict bool

	// Sandbox holds the limits, nil when there are none.
	Sandbox *limits.Sandbox

	// File is the name of the template being rendered, empty if it has none.
	// Load gets another template by name, for tags like {% include %} and {% extends %}.
	// It returns an error matching fs.ErrNotExist when there is no such template.
	File string
	Load func(name string) (*tree.Template, error)
}

// Run renders the template to out.
// Names are looked up in this order: values set inside the template,
// then data, then globals. Missing names give an Undefined value,
// or an error in strict mode.
func Run(ctx context.Context, out io.Writer, template *tree.Template, data any, settings Settings) error {
	r := &renderer{
		ctx:      ctx,
		out:      out,
		data:     data,
		settings: settings,
		scopes:   []map[string]any{{}},
	}
	if settings.File != "" {
		r.files = []string{settings.File}
	}
	return r.renderTemplate(settings.File, template)
}

// maxDepth is how many tags and expressions can be inside each other while
// rendering, with macro calls and includes counted in. It is always on: going
// too deep uses up the stack, and Go can't recover from that. The whole
// program would stop. A level takes under 1 KB, and Go allows 1 GB.
const maxDepth = 50_000

var errTooDeep = errors.New("template goes too deep")

type renderer struct {
	ctx      context.Context
	out      io.Writer
	data     any
	settings Settings

	// scopes hold names set inside the template, like {% set %} values
	// and loop variables. Each loop round adds a scope and removes it after,
	// so a set inside a loop does not leak out. The last scope is the newest.
	scopes []map[string]any

	// file is the template the current node was written in, empty if it has
	// no name. Errors use it. Inside a block it can differ from the template
	// that is being rendered, because the block may come from a child.
	file string

	// escaping is true while printed values are escaped.
	escaping bool

	// blocks are the versions of each block, by block name.
	// The first version is from the template furthest down the extends chain,
	// and that is the one to show. super() shows the next one.
	blocks map[string][]*blockVersion

	// files are the templates being rendered right now, the outer one first.
	// An include of a file already in here would never end, so it is an error.
	files []string

	// importing are the templates being imported right now, to catch loops.
	importing []string

	// macroDepth is how many macro calls we are inside of.
	macroDepth int

	// depth is how many tags and expressions we are inside of.
	depth int

	// iterations is how many loop rounds, macro calls, blocks, includes and
	// imports were done so far. Only counted for the sandbox.
	iterations int

	// written is how many bytes went to out so far.
	written int
}

func (r *renderer) renderNodes(nodes []tree.Node) error {
	for _, node := range nodes {
		if err := r.renderNode(node); err != nil {
			return err
		}
	}
	return nil
}

// write writes text to the output. at is the node the text comes from.
func (r *renderer) write(at tree.Node, text string) error {
	r.written += len(text)
	if err := r.settings.Sandbox.CheckOutput(r.written); err != nil {
		return r.errorAt(at, err)
	}
	_, err := io.WriteString(r.out, text)
	return err
}

// capture renders something into a string instead of the output.
func (r *renderer) capture(render func() error) (string, error) {
	savedOut, savedWritten := r.out, r.written
	var result strings.Builder
	r.out, r.written = &result, 0
	err := render()
	r.out, r.written = savedOut, savedWritten
	return result.String(), err
}

// countIterations adds to the work done so far, and checks the limit.
func (r *renderer) countIterations(count int) error {
	r.iterations += count
	return r.settings.Sandbox.CheckIterations(r.iterations)
}

func (r *renderer) renderNode(node tree.Node) error {
	r.depth++
	defer func() { r.depth-- }()
	if r.depth > maxDepth {
		return r.errorAt(node, errTooDeep)
	}

	switch node := node.(type) {
	case *tree.Text:
		return r.write(node, node.Value)

	case *tree.Print:
		result, err := r.evaluate(node.Value)
		if err != nil {
			return err
		}
		text := value.ToString(result)
		if r.escaping {
			text = string(value.Escape(result))
		}
		return r.write(node, text)

	case *tree.If:
		// show the body of the first branch whose condition is true
		for _, branch := range node.Branches {
			condition, err := r.evaluate(branch.Condition)
			if err != nil {
				return err
			}
			if value.IsTrue(condition) {
				return r.renderNodes(branch.Body)
			}
		}
		return r.renderNodes(node.Else)

	case *tree.For:
		return r.renderFor(node)

	case *tree.Set:
		result, err := r.evaluate(node.Value)
		if err != nil {
			return err
		}
		r.scopes[len(r.scopes)-1][node.Name] = result
		return nil

	case *tree.Include:
		return r.renderInclude(node)

	case *tree.Autoescape:
		saved := r.escaping
		r.escaping = node.On
		err := r.renderNodes(node.Body)
		r.escaping = saved
		return err

	case *tree.Block:
		return r.renderBlock(node, r.blocks[node.Name])

	case *tree.Macro:
		r.scopes[len(r.scopes)-1][node.Name] = r.makeMacro(node)
		return nil

	case *tree.Import:
		return r.renderImport(node)

	case *tree.FromImport:
		return r.renderFromImport(node)
	}
	return fmt.Errorf("unknown node type %T", node)
}

// escapesIn says if values are escaped in something written in this file and
// used here, like a block or an included template. It is when the file asks
// for it, and also when the place using it does: a .txt template included
// in an HTML page must not let raw values into the page.
func (r *renderer) escapesIn(file string) bool {
	return r.escaping || r.settings.Escapes(file)
}

// capturedText is the value for text rendered by a macro or super().
// Text that was escaped is marked safe, so printing it does not escape it again.
func capturedText(text string, escaped bool) any {
	if escaped {
		return escape.SafeString(text)
	}
	return text
}

// loopRound is one round of a for loop.
type loopRound struct {
	values [2]any // the values for the loop names, the second one unused with one name
	item   any    // the item itself, for loop.previtem and loop.nextitem
}

// scope gives a new scope with the loop names and their values.
func (round loopRound) scope(names []string) map[string]any {
	scope := make(map[string]any, len(names)+1) // one more for "loop"
	for i, name := range names {
		scope[name] = round.values[i]
	}
	return scope
}

// renderFor renders {% for %}. It first collects all rounds,
// drops the ones the "if" filter rejects, then renders the body once per round.
func (r *renderer) renderFor(node *tree.For) error {
	items, err := r.evaluate(node.Items)
	if err != nil {
		return err
	}
	// count before the rounds are collected, that alone can be a lot of work
	count, _ := value.Length(items)
	if err := r.countIterations(count); err != nil {
		return r.errorAt(node.Items, err)
	}
	rounds, err := r.loopRounds(node, items)
	if err != nil {
		return err
	}

	if len(rounds) == 0 {
		return r.renderNodes(node.Else)
	}

	for i, round := range rounds {
		// stop early if the caller cancelled or ran out of time
		if err := r.ctx.Err(); err != nil {
			return err
		}

		scope := round.scope(node.Names)
		if _, taken := scope["loop"]; !taken {
			scope["loop"] = &loopState{position: i, rounds: rounds}
		}
		r.scopes = append(r.scopes, scope)
		err := r.renderNodes(node.Body)
		r.scopes = r.scopes[:len(r.scopes)-1]
		if err != nil {
			return err
		}
	}
	return nil
}

// loopRounds works out what each round of the loop gets.
//
// With one name, each item of a list (or each key of a map) is given to it.
// With two names:
//   - a map gives each key and value: {% for key, value in map %}
//   - a list must hold pairs, which are split: {% for a, b in [[1, 2], [3, 4]] %}
func (r *renderer) loopRounds(node *tree.For, items any) ([]loopRound, error) {
	keys, values, isMap := value.MapItems(items)
	var rounds []loopRound
	if isMap && len(node.Names) == 2 {
		rounds = make([]loopRound, len(keys))
		for i, key := range keys {
			rounds[i] = loopRound{values: [2]any{key, values[i]}, item: []any{key, values[i]}}
		}
	} else {
		list, ok := value.List(items)
		if !ok {
			return nil, r.errorAt(node.Items, fmt.Errorf("can't loop over %s", value.TypeName(items)))
		}
		rounds = make([]loopRound, len(list))
		for i, item := range list {
			values, err := r.loopValues(node, item)
			if err != nil {
				return nil, err
			}
			rounds[i] = loopRound{values: values, item: item}
		}
	}

	if node.Filter == nil {
		return rounds, nil
	}
	return r.filterRounds(node, rounds)
}

// loopValues gives the values for the loop names for one item.
func (r *renderer) loopValues(node *tree.For, item any) ([2]any, error) {
	if len(node.Names) == 1 {
		return [2]any{item}, nil
	}
	pair, ok := value.List(item)
	if !ok || len(pair) != 2 {
		return [2]any{}, r.errorAt(node, fmt.Errorf("can't split %s into two names, need a pair", value.TypeName(item)))
	}
	return [2]any{pair[0], pair[1]}, nil
}

// filterRounds keeps only the rounds where the loop's "if" is true.
// This happens before the loop runs, so loop.index and loop.length
// count only the rounds that are kept, the same as Jinja.
func (r *renderer) filterRounds(node *tree.For, rounds []loopRound) ([]loopRound, error) {
	var kept []loopRound
	for _, round := range rounds {
		// this is a loop too, so it can also be stopped early
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}
		r.scopes = append(r.scopes, round.scope(node.Names))
		condition, err := r.evaluate(node.Filter)
		r.scopes = r.scopes[:len(r.scopes)-1]
		if err != nil {
			return nil, err
		}
		if value.IsTrue(condition) {
			kept = append(kept, round)
		}
	}
	return kept, nil
}

// loopState is the "loop" variable of one round. Most loops use one or two of
// its values, or none, so they are worked out only when asked for.
type loopState struct {
	position int
	rounds   []loopRound
	info     map[string]any // set by all
}

// attribute gives loop.name.
func (l *loopState) attribute(name string) any {
	count := len(l.rounds)
	switch name {
	case "index":
		return int64(l.position + 1)
	case "index0":
		return int64(l.position)
	case "revindex":
		return int64(count - l.position)
	case "revindex0":
		return int64(count - l.position - 1)
	case "first":
		return l.position == 0
	case "last":
		return l.position == count-1
	case "length":
		return int64(count)
	case "previtem":
		if l.position > 0 {
			return l.rounds[l.position-1].item
		}
	case "nextitem":
		if l.position < count-1 {
			return l.rounds[l.position+1].item
		}
	case "cycle":
		// loop.cycle("odd", "even") picks the next value each round
		return func(choices ...any) any {
			if len(choices) == 0 {
				return value.Undefined{Name: "cycle"}
			}
			return choices[l.position%len(choices)]
		}
	}
	return value.Undefined{Name: name}
}

// loopNames are all the names in the "loop" variable.
var loopNames = []string{
	"index", "index0", "revindex", "revindex0", "first", "last", "length", "previtem", "nextitem", "cycle",
}

// all gives the whole "loop" variable as a map, for templates that use it
// without a name after it, like {{ loop["index"] }} or {% set outer = loop %}.
func (l *loopState) all() map[string]any {
	if l.info == nil {
		l.info = make(map[string]any, len(loopNames))
		for _, name := range loopNames {
			l.info[name] = l.attribute(name)
		}
	}
	return l.info
}

// renderInclude renders {% include %}: another template, in this place.
func (r *renderer) renderInclude(node *tree.Include) error {
	names, err := r.includeNames(node)
	if err != nil {
		return err
	}
	file, template, err := r.loadFirst(node, names, node.IgnoreMissing)
	if err != nil || file == "" {
		return err
	}
	if slices.Contains(r.files, file) {
		chain := strings.Join(append(r.files, file), " includes ")
		return r.errorAt(node, fmt.Errorf("include loop: %s", chain))
	}
	depth := len(r.files) + 1
	if r.settings.File != "" {
		depth-- // files starts with the page itself, which is not an include
	}
	if err := r.settings.Sandbox.CheckDepth(depth, "includes"); err != nil {
		return r.errorAt(node, err)
	}
	if err := r.countIterations(1); err != nil {
		return r.errorAt(node, err)
	}

	// with context, the included template sees everything this one sees,
	// and gets its own scope so its {% set %} values do not leak back out.
	// Without context, it sees only globals.
	savedScopes, savedData, savedFiles := r.scopes, r.data, r.files
	if node.WithoutContext {
		r.scopes = []map[string]any{{}}
		r.data = nil
	} else {
		r.scopes = append(r.scopes, map[string]any{})
	}
	r.files = append(r.files, file)
	err = r.renderTemplate(file, template)
	r.scopes, r.data, r.files = savedScopes, savedData, savedFiles
	return err
}

// includeNames works out which templates an include asks for:
// one name, or a list of names to try in order.
func (r *renderer) includeNames(node *tree.Include) ([]string, error) {
	result, err := r.evaluate(node.Name)
	if err != nil {
		return nil, err
	}
	items := []any{result}
	if value.IsList(result) {
		items, _ = value.List(result)
	}

	var names []string
	for _, item := range items {
		name, isString := value.String(item)
		if !isString {
			return nil, r.errorAt(node.Name, fmt.Errorf("include needs a template name, got %s", value.TypeName(item)))
		}
		if name == "" {
			return nil, r.errorAt(node.Name, errors.New("include needs a template name, got an empty string"))
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil, r.errorAt(node.Name, errors.New("include needs a template name, got an empty list"))
	}
	return names, nil
}

// loadFirst loads the first of names that exists, and returns its name and template.
// If none exist, it returns an error, or an empty name with ignoreMissing.
// at is the tag that asks for the template.
func (r *renderer) loadFirst(at placed, names []string, ignoreMissing bool) (string, *tree.Template, error) {
	if r.settings.Load == nil {
		return "", nil, r.errorAt(at, errors.New("no way to load templates"))
	}
	for _, name := range names {
		template, err := r.settings.Load(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, r.errorAt(at, err)
		}
		return name, template, nil
	}

	if ignoreMissing {
		return "", nil, nil
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = fmt.Sprintf("%q", name)
	}
	message := fmt.Sprintf("none of the templates %s were found", strings.Join(quoted, ", "))
	if len(names) == 1 {
		message = fmt.Sprintf("template %s not found", quoted[0])
	}
	// keep fs.ErrNotExist inside, so callers can check for it with errors.Is
	return "", nil, &tree.Error{Position: at.Where(), File: r.file, Message: message, Err: fs.ErrNotExist}
}

// placed is anything with a position: a node, an expression or an extends tag.
type placed interface{ Where() tree.Position }

// errorAt adds the template file and position to an error.
// If the error already has a position from deeper inside, that one is kept,
// because it points closer to the real problem.
func (r *renderer) errorAt(at placed, err error) error {
	var templateError *tree.Error
	if errors.As(err, &templateError) {
		return err
	}
	return &tree.Error{Position: at.Where(), File: r.file, Message: err.Error(), Err: err}
}
