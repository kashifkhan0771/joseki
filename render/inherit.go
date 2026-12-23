package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// blockVersion is one template's version of a block.
type blockVersion struct {
	file  string // the template it was written in
	block *tree.Block

	// active is true while this version is being rendered,
	// to catch a block that ends up inside itself
	active bool
}

// renderTemplate renders a whole template.
//
// If it extends a parent, the parent is what gets rendered, with the blocks
// of the child put in. The parent can have its own parent, and so on, so
// this first walks up to the top and collects the blocks on the way.
func (r *renderer) renderTemplate(file string, template *tree.Template) error {
	savedFile, savedBlocks, savedEscaping := r.file, r.blocks, r.escaping
	defer func() { r.file, r.blocks, r.escaping = savedFile, savedBlocks, savedEscaping }()

	r.file, r.escaping = file, r.escapesIn(file)
	r.blocks = map[string][]*blockVersion{}
	var chain []string
	if file != "" {
		chain = []string{file}
	}

	for {
		for _, block := range template.Blocks {
			version := &blockVersion{file: r.file, block: block}
			r.blocks[block.Name] = append(r.blocks[block.Name], version)
		}
		if template.Extends == nil {
			return r.renderNodes(template.Body)
		}

		parentFile, parent, err := r.loadNamed("extends", template.Extends, template.Extends.Name)
		if err != nil {
			return err
		}
		looped := slices.Contains(chain, parentFile)
		chain = append(chain, parentFile)
		if looped {
			return r.errorAt(template.Extends, fmt.Errorf("extends loop: %s", strings.Join(chain, " extends ")))
		}

		// The body of a child is not shown. Only the tags that define names
		// run, so its blocks and its parents can use them.
		if err := r.runDefinitions(template.Body); err != nil {
			return err
		}
		r.file, r.escaping, template = parentFile, r.escapesIn(parentFile), parent
	}
}

// runDefinitions runs only the tags that define names: set, macro, import
// and from. It is used where the rest of a template's body is not shown.
func (r *renderer) runDefinitions(nodes []tree.Node) error {
	for _, node := range nodes {
		switch node.(type) {
		case *tree.Set, *tree.Macro, *tree.Import, *tree.FromImport:
			if err := r.renderNode(node); err != nil {
				return err
			}
		}
	}
	return nil
}

// loadNamed loads the one template a tag asks for.
// tag is the tag's word, like "extends", used in errors.
func (r *renderer) loadNamed(tag string, at placed, name tree.Expression) (string, *tree.Template, error) {
	result, err := r.evaluate(name)
	if err != nil {
		return "", nil, err
	}
	file, isString := value.String(result)
	if !isString {
		return "", nil, r.errorAt(name, fmt.Errorf("%s needs a template name, got %s", tag, value.TypeName(result)))
	}
	if file == "" {
		return "", nil, r.errorAt(name, fmt.Errorf("%s needs a template name, got an empty string", tag))
	}
	return r.loadFirst(at, []string{file}, false)
}

// renderBlock renders the first of versions. The rest are for super().
// at is what asked for the block: the block tag itself.
func (r *renderer) renderBlock(at *tree.Block, versions []*blockVersion) error {
	version := versions[0]
	if version.active {
		return r.errorAt(at, fmt.Errorf("block %q is inside itself", at.Name))
	}
	if err := r.countIterations(1); err != nil {
		return r.errorAt(at, err)
	}

	savedFile, savedScopes, savedEscaping := r.file, r.scopes, r.escaping
	r.file, r.escaping = version.file, r.escapesIn(version.file)
	// the block gets its own scope, so its {% set %} values do not leak out
	r.scopes = append(r.scopes, map[string]any{"super": r.superFunction(version.block, versions[1:])})
	version.active = true

	err := r.renderNodes(version.block.Body)

	version.active = false
	r.file, r.scopes, r.escaping = savedFile, savedScopes, savedEscaping
	return err
}

// superFunction makes the super() function for a block.
// It gives the parent's version of the block as text.
func (r *renderer) superFunction(block *tree.Block, parents []*blockVersion) func() (any, error) {
	// an included template can call super() of the block around it,
	// so remember which blocks belong to this one
	blocks := r.blocks

	return func() (any, error) {
		if len(parents) == 0 {
			return nil, fmt.Errorf("super() has nothing to show, no parent template has a block %q", block.Name)
		}

		savedBlocks := r.blocks
		r.blocks = blocks
		text, err := r.capture(func() error { return r.renderBlock(block, parents) })
		r.blocks = savedBlocks
		return capturedText(text, r.escapesIn(parents[0].file)), err
	}
}
