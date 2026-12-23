// Package check finds mistakes in a template without rendering it.
//
// It walks the tree the way the render package does, but works with Go types
// instead of values. When it can't know something, like what is in a
// map[string]any, it says nothing. So a clean check does not promise that
// rendering works, but what it reports is worth fixing.
//
// This file checks the template body. expression.go checks the values in it.
package check

import (
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"
	"strings"

	"github.com/kashifkhan0771/joseki/render"
	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// maxDepth is how many tags and expressions can be inside each other.
// Going too deep uses up the stack, and Go can't recover from that.
const maxDepth = 50_000

// maxTemplates is how many includes and blocks are checked in one run.
// Templates that include each other can double the work at every step.
const maxTemplates = 10_000

// maxProblems is how many problems one run reports. Showing each one takes
// time, and nobody reads more than this.
const maxProblems = 100

// Template checks a template and every template it uses by a fixed name.
//
// data is the type of the data it will be rendered with. With a nil data,
// names are not checked, only things like unknown filters.
func Template(template *tree.Template, data reflect.Type, settings render.Settings) []*tree.Error {
	c := &checker{
		settings:   settings,
		data:       value.KnownType(data),
		hasData:    data != nil,
		checkNames: data != nil,
		scopes:     []scope{{}},
		modules:    map[string]*module{},
		seen:       map[string]bool{},
	}
	if settings.File != "" {
		c.files = []string{settings.File}
	}
	c.template(settings.File, template)

	// Checking a macro can find more macros, so the list can grow meanwhile.
	for i := 0; i < len(c.macros); i++ {
		c.macros[i]()
	}
	sortProblems(c.problems)
	return c.problems
}

// scope holds what is known about names set inside the template.
type scope map[string]kind

// kind is what we know about a value. The zero kind means "nothing".
// At most one of the fields is set.
type kind struct {
	goType reflect.Type
	macro  *tree.Macro
	module *module
	super  *superBlock
}

// module holds the names an imported template defines.
type module struct {
	file  string
	names scope
}

// blockVersion is one template's version of a block.
type blockVersion struct {
	file   string
	block  *tree.Block
	active bool // true while it is being checked, to catch a block inside itself
}

// superBlock is what super() shows: the parent's versions of a block.
type superBlock struct {
	block   *tree.Block
	parents []*blockVersion
	blocks  map[string][]*blockVersion
	checked bool
}

type checker struct {
	settings render.Settings
	problems []*tree.Error
	seen     map[string]bool // problems already reported

	// these work the same as in the renderer
	data      reflect.Type
	scopes    []scope
	file      string
	files     []string
	importing []string
	blocks    map[string][]*blockVersion
	depth     int

	// hasData is false when the type of the data was not given.
	// checkNames is false then too, and also while checking blocks of a parent
	// we can't see, because names can come from there.
	hasData    bool
	checkNames bool

	// shown are the names of the blocks that were checked in this template
	shown map[string]bool

	// modules are the imported files checked so far. An imported file sees
	// only globals, so it is the same everywhere and is checked once.
	modules map[string]*module

	// macros are macro bodies still to check. They wait until the end,
	// because a macro can use names that are set after it.
	macros []func()

	templates int // how many includes and blocks were checked
}

// report adds a problem, unless the same one was found before. An include
// used in many places would otherwise report its problems many times.
func (c *checker) report(at placed, format string, arguments ...any) {
	c.add(&tree.Error{Position: at.Where(), File: c.file, Message: fmt.Sprintf(format, arguments...)})
}

func (c *checker) add(problem *tree.Error) {
	key := fmt.Sprintf("%s:%s", problem.File, problem)
	if !c.seen[key] && len(c.problems) < maxProblems {
		c.seen[key] = true
		c.problems = append(c.problems, problem)
	}
}

// sortProblems puts problems in the order of their lines, file by file.
// Files keep the order they were found in.
func sortProblems(problems []*tree.Error) {
	order := map[string]int{}
	for _, problem := range problems {
		if _, found := order[problem.File]; !found {
			order[problem.File] = len(order)
		}
	}
	slices.SortStableFunc(problems, func(a, b *tree.Error) int {
		if a.File != b.File {
			return order[a.File] - order[b.File]
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return a.Column - b.Column
	})
}

// placed is anything with a position: a node, an expression or an extends tag.
type placed interface{ Where() tree.Position }

// goDeeper is called for each node and expression.
// The caller must lower depth again when it is done.
func (c *checker) goDeeper(at placed) bool {
	c.depth++
	if c.depth > maxDepth {
		c.report(at, "template goes too deep")
		return false
	}
	return true
}

// countTemplate counts an include or block, and says if we may go on.
func (c *checker) countTemplate(at placed) bool {
	c.templates++
	if c.templates == maxTemplates+1 {
		c.report(at, "more than %d includes and blocks, the rest is not checked", maxTemplates)
	}
	return c.templates <= maxTemplates
}

// template checks a whole template, with the parents it extends.
// See renderTemplate in the render package.
func (c *checker) template(file string, template *tree.Template) {
	savedFile, savedBlocks, savedShown, savedNames := c.file, c.blocks, c.shown, c.checkNames
	defer func() { c.file, c.blocks, c.shown, c.checkNames = savedFile, savedBlocks, savedShown, savedNames }()

	c.file, c.blocks, c.shown = file, map[string][]*blockVersion{}, map[string]bool{}
	var chain []string
	if file != "" {
		chain = []string{file}
	}

	// children are the blocks that need a parent to show them
	type childBlock struct {
		file  string
		block *tree.Block
	}
	var children []childBlock

	for {
		for _, block := range template.Blocks {
			c.blocks[block.Name] = append(c.blocks[block.Name], &blockVersion{file: c.file, block: block})
		}
		if template.Extends == nil {
			c.nodes(template.Body)
			break
		}
		for _, node := range template.Body {
			if block, isBlock := node.(*tree.Block); isBlock {
				children = append(children, childBlock{c.file, block})
			}
		}

		parentFile, parent := c.loadNamed("extends", template.Extends, template.Extends.Name)
		if parent != nil && slices.Contains(chain, parentFile) {
			c.report(template.Extends, "extends loop: %s", strings.Join(append(chain, parentFile), " extends "))
			parent = nil
		}
		c.definitions(template.Body)
		if parent == nil {
			// We can't see the parent, and it may set names the blocks use.
			// Check the blocks for everything else.
			c.checkNames = false
			for _, child := range children {
				c.file = child.file
				c.block(child.block, c.blocks[child.block.Name])
			}
			return
		}
		chain = append(chain, parentFile)
		c.file, template = parentFile, parent
	}

	// A block that no parent has is never shown, so its name is likely wrong.
	for _, child := range children {
		versions := c.blocks[child.block.Name]
		isHighest := versions[len(versions)-1].block == child.block
		if isHighest && !c.shown[child.block.Name] && c.templates <= maxTemplates {
			c.file = child.file
			c.report(child.block, "block %q is never shown, no parent template has it", child.block.Name)
		}
	}
}

// definitions checks only the tags that run where the rest of a body is not shown.
func (c *checker) definitions(nodes []tree.Node) {
	for _, node := range nodes {
		switch node.(type) {
		case *tree.Set, *tree.Macro, *tree.Import, *tree.FromImport:
			c.node(node)
		}
	}
}

func (c *checker) nodes(nodes []tree.Node) {
	for _, node := range nodes {
		c.node(node)
	}
}

// inScope checks something with one more scope, and removes the scope after.
func (c *checker) inScope(names scope, check func()) {
	saved := c.scopes
	c.scopes = append(slices.Clip(c.scopes), names)
	check()
	c.scopes = saved
}

func (c *checker) node(node tree.Node) {
	defer func() { c.depth-- }()
	if !c.goDeeper(node) {
		return
	}

	switch node := node.(type) {
	case *tree.Print:
		c.expression(node.Value)
	case *tree.If:
		c.ifNode(node)
	case *tree.For:
		c.forNode(node)
	case *tree.Set:
		c.set(node.Name, c.expression(node.Value))
	case *tree.Include:
		c.include(node)
	case *tree.Autoescape:
		c.nodes(node.Body)
	case *tree.Block:
		c.block(node, c.blocks[node.Name])
	case *tree.Macro:
		c.macro(node)
	case *tree.Import:
		c.set(node.Name, kind{module: c.importModule("import", node, node.Template)})
	case *tree.FromImport:
		c.fromImport(node)
	}
}

// set remembers what a name holds. The tag may be inside an {% if %} that does
// not run, so when the name already holds something else, we know nothing.
func (c *checker) set(name string, given kind) {
	if before, found := c.find(name); found && before != given {
		given = kind{}
	}
	c.scopes[len(c.scopes)-1][name] = given
}

func (c *checker) ifNode(node *tree.If) {
	for _, branch := range node.Branches {
		c.expression(branch.Condition)
		result := c.always(branch.Condition)
		if result != alwaysFalse {
			c.nodes(branch.Body)
		}
		if result == alwaysTrue {
			return // the other branches never run
		}
	}
	c.nodes(node.Else)
}

// loopVariable has the names of the "loop" variable, with their types.
// Its fields must match loopNames in the render package.
type loopVariable struct {
	Index     int64            `joseki:"index"`
	Index0    int64            `joseki:"index0"`
	Revindex  int64            `joseki:"revindex"`
	Revindex0 int64            `joseki:"revindex0"`
	First     bool             `joseki:"first"`
	Last      bool             `joseki:"last"`
	Length    int64            `joseki:"length"`
	Previtem  any              `joseki:"previtem"`
	Nextitem  any              `joseki:"nextitem"`
	Cycle     func(...any) any `joseki:"cycle"`
}

func (c *checker) forNode(node *tree.For) {
	items := c.expression(node.Items)
	key, item, ok := value.ItemTypes(items.goType)
	if !ok {
		c.report(node.Items, "can't loop over %s", typeName(items.goType))
	}

	names := scope{}
	if len(node.Names) == 1 {
		names[node.Names[0]] = kind{goType: key}
	} else if inner := value.InnerType(items.goType); inner != nil && inner.Kind() == reflect.Map {
		names[node.Names[0]], names[node.Names[1]] = kind{goType: key}, kind{goType: item}
	} else {
		// each item is a pair, which gives both names
		first, _, ok := value.ItemTypes(key)
		if !ok {
			c.report(node, "can't split %s into two names, need a pair", typeName(key))
		}
		names[node.Names[0]], names[node.Names[1]] = kind{goType: first}, kind{goType: first}
	}

	if node.Filter != nil {
		c.inScope(names, func() { c.expression(node.Filter) })
	}
	body := scope{"loop": {goType: reflect.TypeFor[loopVariable]()}}
	for name, found := range names {
		body[name] = found
	}
	c.inScope(body, func() { c.nodes(node.Body) })
	c.nodes(node.Else)
}

// block checks the first of versions. The rest are for super().
func (c *checker) block(at *tree.Block, versions []*blockVersion) {
	version := versions[0]
	if version.active {
		c.report(at, "block %q is inside itself", at.Name)
		return
	}
	if !c.countTemplate(at) {
		return
	}
	c.shown[at.Name] = true

	savedFile := c.file
	c.file, version.active = version.file, true
	super := &superBlock{block: version.block, parents: versions[1:], blocks: c.blocks}
	c.inScope(scope{"super": {super: super}}, func() { c.nodes(version.block.Body) })
	c.file, version.active = savedFile, false
}

// macro remembers a macro, and puts its body on the list to check later.
func (c *checker) macro(node *tree.Macro) {
	c.set(node.Name, kind{macro: node})

	file, data, scopes, checkNames := c.file, c.data, c.scopes, c.checkNames
	c.macros = append(c.macros, func() {
		c.file, c.data, c.scopes, c.checkNames = file, data, scopes, checkNames
		parameters := scope{}
		c.inScope(parameters, func() {
			for _, parameter := range node.Parameters {
				if parameter.Default != nil {
					c.expression(parameter.Default)
				}
				parameters[parameter.Name] = kind{} // the caller can pass anything
			}
			c.nodes(node.Body)
		})
	})
}

// ----- Other templates -----

// fixedName gives the text of an expression written as plain text, like "base.html".
// Other names are only known when the template runs.
func fixedName(expression tree.Expression) (string, bool) {
	literal, isLiteral := expression.(*tree.Literal)
	if !isLiteral {
		return "", false
	}
	return value.String(literal.Value)
}

// loadNamed loads the template a tag asks for.
// The template is nil when it can't be loaded, or its name is not known yet.
func (c *checker) loadNamed(tag string, at placed, name tree.Expression) (string, *tree.Template) {
	c.expression(name)
	file, isFixed := fixedName(name)
	if !isFixed {
		if literal, isLiteral := name.(*tree.Literal); isLiteral {
			c.report(name, "%s needs a template name, got %s", tag, value.TypeName(literal.Value))
		}
		return "", nil
	}
	if file == "" {
		c.report(name, "%s needs a template name, got an empty string", tag)
		return "", nil
	}
	template, err := c.load(file)
	if errors.Is(err, fs.ErrNotExist) {
		c.report(at, "template %q not found", file)
	} else if err != nil {
		c.loadProblem(at, err)
	}
	return file, template
}

func (c *checker) load(file string) (*tree.Template, error) {
	if c.settings.Load == nil {
		return nil, errors.New("no way to load templates")
	}
	return c.settings.Load(file)
}

// loadProblem reports a template that exists but can't be used.
// A mistake inside that template is reported at its own place.
func (c *checker) loadProblem(at placed, err error) {
	var templateError *tree.Error
	if errors.As(err, &templateError) {
		c.add(templateError)
		return
	}
	c.report(at, "%v", err)
}

func (c *checker) include(node *tree.Include) {
	c.expression(node.Name)

	names := []tree.Expression{node.Name}
	if list, isList := node.Name.(*tree.List); isList {
		names = list.Items
	}
	for _, name := range names {
		file, isFixed := fixedName(name)
		if !isFixed {
			return // this one may be used, and we can't tell which it is
		}
		template, err := c.load(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			c.loadProblem(node, err)
			return
		}
		c.included(node, file, template)
		return
	}

	switch {
	case node.IgnoreMissing:
	case len(names) == 1:
		file, _ := fixedName(names[0])
		c.report(node, "template %q not found", file)
	default:
		c.report(node, "none of the templates in this list were found")
	}
}

// included checks an included template, in the place it is used.
func (c *checker) included(node *tree.Include, file string, template *tree.Template) {
	if slices.Contains(c.files, file) {
		c.report(node, "include loop: %s", strings.Join(append(slices.Clip(c.files), file), " includes "))
		return
	}
	if !c.countTemplate(node) {
		return
	}

	savedScopes, savedData, savedFiles := c.scopes, c.data, c.files
	if node.WithoutContext {
		c.scopes, c.data = nil, reflect.TypeFor[struct{}]()
	}
	c.files = append(slices.Clip(c.files), file)
	c.inScope(scope{}, func() { c.template(file, template) })
	c.scopes, c.data, c.files = savedScopes, savedData, savedFiles
}

func (c *checker) fromImport(node *tree.FromImport) {
	imported := c.importModule("from", node, node.Template)
	for _, wanted := range node.Names {
		var found kind
		if imported != nil {
			var ok bool
			if found, ok = imported.names[wanted.Name]; !ok {
				c.report(wanted, "template %q has no %q to import", imported.file, wanted.Name)
			}
		}
		c.set(wanted.Alias, found)
	}
}

// importModule checks an imported template and returns the names it defines,
// or nil when they are not known.
func (c *checker) importModule(tag string, at placed, name tree.Expression) *module {
	file, template := c.loadNamed(tag, at, name)
	if template == nil {
		return nil
	}
	if slices.Contains(c.importing, file) {
		c.report(at, "import loop: %s", strings.Join(append(slices.Clip(c.importing), file), " imports "))
		return nil
	}
	if done, found := c.modules[file]; found {
		return done
	}

	imported := &module{file: file, names: scope{}}
	savedFile, savedData, savedScopes, savedImporting, savedNames := c.file, c.data, c.scopes, c.importing, c.checkNames
	c.checkNames = c.hasData
	c.file, c.data, c.scopes = file, reflect.TypeFor[struct{}](), []scope{imported.names}
	c.importing = append(slices.Clip(c.importing), file)
	c.definitions(template.Body)
	c.file, c.data, c.scopes, c.importing, c.checkNames = savedFile, savedData, savedScopes, savedImporting, savedNames
	c.modules[file] = imported
	return imported
}
