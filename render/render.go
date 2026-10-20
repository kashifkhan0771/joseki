// Package render walks the template tree and writes the output,
// using the Go data passed in.
//
// This file renders the template body: text, {{ }}, if, for, set and include.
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

	"github.com/kashifkhan0771/joseki/filters"
	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// Settings are the shared things a template can use besides its data.
type Settings struct {
	Filters map[string]filters.Filter
	Tests   map[string]filters.Test
	Globals map[string]any

	// File is the name of the template being rendered, empty if it has none.
	// Load gets another template by name, for {% include %}.
	// It returns an error matching fs.ErrNotExist when there is no such template.
	File string
	Load func(name string) ([]tree.Node, error)
}

// Run renders the template tree to out.
// Names are looked up in this order: values set inside the template,
// then data, then globals. Missing names give an Undefined value.
func Run(ctx context.Context, out io.Writer, nodes []tree.Node, data any, settings Settings) error {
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
	return r.renderNodes(nodes)
}

type renderer struct {
	ctx      context.Context
	out      io.Writer
	data     any
	settings Settings

	// scopes hold names set inside the template, like {% set %} values
	// and loop variables. Each loop round adds a scope and removes it after,
	// so a set inside a loop does not leak out. The last scope is the newest.
	scopes []map[string]any

	// files are the templates being rendered right now, the outer one first.
	// An include of a file already in here would never end, so it is an error.
	files []string
}

func (r *renderer) renderNodes(nodes []tree.Node) error {
	for _, node := range nodes {
		if err := r.renderNode(node); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) renderNode(node tree.Node) error {
	switch node := node.(type) {
	case *tree.Text:
		_, err := io.WriteString(r.out, node.Value)
		return err

	case *tree.Print:
		result, err := r.evaluate(node.Value)
		if err != nil {
			return err
		}
		_, err = io.WriteString(r.out, value.ToString(result))
		return err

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
	}
	return fmt.Errorf("unknown node type %T", node)
}

// loopRound is one round of a for loop.
type loopRound struct {
	names map[string]any // the loop names and their values for this round
	item  any            // the item itself, for loop.previtem and loop.nextitem
}

// renderFor renders {% for %}. It first collects all rounds,
// drops the ones the "if" filter rejects, then renders the body once per round.
func (r *renderer) renderFor(node *tree.For) error {
	items, err := r.evaluate(node.Items)
	if err != nil {
		return err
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

		scope := map[string]any{"loop": loopInfo(i, rounds)}
		for name, item := range round.names {
			scope[name] = item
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
	var rounds []loopRound

	keys, values, isMap := value.MapItems(items)
	if isMap && len(node.Names) == 2 {
		for i, key := range keys {
			names := map[string]any{node.Names[0]: key, node.Names[1]: values[i]}
			rounds = append(rounds, loopRound{names: names, item: []any{key, values[i]}})
		}
	} else {
		list, ok := value.List(items)
		if !ok {
			return nil, r.errorAt(node.Items, fmt.Errorf("can't loop over %s", value.TypeName(items)))
		}
		for _, item := range list {
			names, err := r.loopNames(node, item)
			if err != nil {
				return nil, err
			}
			rounds = append(rounds, loopRound{names: names, item: item})
		}
	}

	if node.Filter == nil {
		return rounds, nil
	}
	return r.filterRounds(node, rounds)
}

// loopNames gives the loop names their values for one item.
func (r *renderer) loopNames(node *tree.For, item any) (map[string]any, error) {
	if len(node.Names) == 1 {
		return map[string]any{node.Names[0]: item}, nil
	}
	pair, ok := value.List(item)
	if !ok || len(pair) != 2 {
		return nil, r.errorAt(node, fmt.Errorf("can't split %s into two names, need a pair", value.TypeName(item)))
	}
	return map[string]any{node.Names[0]: pair[0], node.Names[1]: pair[1]}, nil
}

// filterRounds keeps only the rounds where the loop's "if" is true.
// This happens before the loop runs, so loop.index and loop.length
// count only the rounds that are kept, the same as Jinja.
func (r *renderer) filterRounds(node *tree.For, rounds []loopRound) ([]loopRound, error) {
	var kept []loopRound
	for _, round := range rounds {
		r.scopes = append(r.scopes, round.names)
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

// loopInfo builds the "loop" variable for round i.
func loopInfo(i int, rounds []loopRound) map[string]any {
	count := len(rounds)
	info := map[string]any{
		"index":     int64(i + 1),
		"index0":    int64(i),
		"revindex":  int64(count - i),
		"revindex0": int64(count - i - 1),
		"first":     i == 0,
		"last":      i == count-1,
		"length":    int64(count),
		"previtem":  value.Undefined{Name: "previtem"},
		"nextitem":  value.Undefined{Name: "nextitem"},

		// loop.cycle("odd", "even") picks the next value each round
		"cycle": func(choices ...any) any {
			if len(choices) == 0 {
				return value.Undefined{Name: "cycle"}
			}
			return choices[i%len(choices)]
		},
	}
	if i > 0 {
		info["previtem"] = rounds[i-1].item
	}
	if i < count-1 {
		info["nextitem"] = rounds[i+1].item
	}
	return info
}

// renderInclude renders {% include %}: another template, in this place.
func (r *renderer) renderInclude(node *tree.Include) error {
	names, err := r.includeNames(node)
	if err != nil {
		return err
	}
	file, nodes, err := r.loadFirst(node, names)
	if err != nil || file == "" {
		return err
	}
	if slices.Contains(r.files, file) {
		chain := strings.Join(append(r.files, file), " includes ")
		return r.errorAt(node, fmt.Errorf("include loop: %s", chain))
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
	err = r.renderNodes(nodes)
	r.scopes, r.data, r.files = savedScopes, savedData, savedFiles

	// a problem inside the included template belongs to that file
	var templateError *tree.Error
	if errors.As(err, &templateError) && templateError.File == "" {
		templateError.File = file
	}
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
		name, isString := item.(string)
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

// loadFirst loads the first of names that exists, and returns its name and nodes.
// If none exist, it returns an error, or an empty name with "ignore missing".
func (r *renderer) loadFirst(node *tree.Include, names []string) (string, []tree.Node, error) {
	if r.settings.Load == nil {
		return "", nil, r.errorAt(node, errors.New("can't include, no way to load templates"))
	}
	for _, name := range names {
		nodes, err := r.settings.Load(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, r.errorAt(node, err)
		}
		return name, nodes, nil
	}

	if node.IgnoreMissing {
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
	return "", nil, &tree.Error{Position: node.Where(), Message: message, Err: fs.ErrNotExist}
}

// errorAt adds the template position to an error.
// If the error already has a position from deeper inside, that one is kept,
// because it points closer to the real problem.
func (r *renderer) errorAt(at interface{ Where() tree.Position }, err error) error {
	var templateError *tree.Error
	if errors.As(err, &templateError) {
		return err
	}
	return &tree.Error{Position: at.Where(), Message: err.Error(), Err: err}
}
