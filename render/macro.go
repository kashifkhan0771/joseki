package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kashifkhan0771/joseki/tree"
	"github.com/kashifkhan0771/joseki/value"
)

// maxMacroDepth is how many macro calls can be inside each other.
// A macro that calls itself forever would use up the stack, and Go can't
// recover from that: the whole program would stop.
const maxMacroDepth = 1000

// macro is a macro as a template value. It has its own type, so a call can
// tell it apart from a plain Go function and give it named arguments.
type macro func(arguments value.Arguments) (any, error)

// makeMacro makes the value for {% macro %}.
//
// The body sees what is visible where the macro is written, not where it is
// called. The scopes are shared, not copied, so a macro also sees names
// that are set after it, like another macro further down.
func (r *renderer) makeMacro(node *tree.Macro) macro {
	names := make([]string, len(node.Parameters))
	for i, parameter := range node.Parameters {
		names[i] = parameter.Name
	}
	// Clip makes a later append copy the list. Without it, a call could
	// overwrite a scope that the caller is still using.
	file, data, scopes, escaping := r.file, r.data, slices.Clip(r.scopes), r.escaping

	return func(arguments value.Arguments) (any, error) {
		given, err := arguments.Bind(names...)
		if err != nil {
			return nil, fmt.Errorf("macro %s: %w", node.Name, err)
		}
		if err := r.settings.Sandbox.CheckDepth(r.macroDepth+1, "macro calls"); err != nil {
			return nil, fmt.Errorf("macro %s: %w", node.Name, err)
		}
		if err := r.countIterations(1); err != nil {
			return nil, fmt.Errorf("macro %s: %w", node.Name, err)
		}
		if r.macroDepth >= maxMacroDepth {
			return nil, fmt.Errorf("macro %s: more than %d macro calls inside each other", node.Name, maxMacroDepth)
		}
		// macros can call each other many times without any loop
		if err := r.ctx.Err(); err != nil {
			return nil, err
		}

		savedFile, savedData, savedScopes, savedEscaping := r.file, r.data, r.scopes, r.escaping
		r.file, r.data = file, data
		r.scopes = append(scopes, map[string]any{})
		// escape when the macro's own file asks for it, or the caller does
		escaped := escaping || r.escaping
		r.escaping = escaped
		r.macroDepth++

		var text string
		err = r.setParameters(node.Parameters, given)
		if err == nil {
			text, err = r.capture(func() error { return r.renderNodes(node.Body) })
		}

		r.macroDepth--
		r.file, r.data, r.scopes, r.escaping = savedFile, savedData, savedScopes, savedEscaping
		return capturedText(text, escaped), err
	}
}

// setParameters puts the given values in the macro's own scope, one by one,
// so a default can use the parameters before it.
func (r *renderer) setParameters(parameters []tree.Parameter, given []any) error {
	scope := r.scopes[len(r.scopes)-1]
	for i, parameter := range parameters {
		result := given[i]
		if value.IsUndefined(result) && parameter.Default != nil {
			var err error
			if result, err = r.evaluate(parameter.Default); err != nil {
				return err
			}
		}
		scope[parameter.Name] = result
	}
	return nil
}

// renderImport renders {% import template as name %}.
func (r *renderer) renderImport(node *tree.Import) error {
	_, names, err := r.importNames("import", node, node.Template)
	if err != nil {
		return err
	}
	r.scopes[len(r.scopes)-1][node.Name] = names
	return nil
}

// renderFromImport renders {% from template import name, other as alias %}.
func (r *renderer) renderFromImport(node *tree.FromImport) error {
	file, names, err := r.importNames("from", node, node.Template)
	if err != nil {
		return err
	}
	for _, wanted := range node.Names {
		found, ok := names[wanted.Name]
		if !ok {
			return r.errorAt(wanted, fmt.Errorf("template %q has no %q to import", file, wanted.Name))
		}
		r.scopes[len(r.scopes)-1][wanted.Alias] = found
	}
	return nil
}

// importNames loads a template and returns the names it defines.
// The template sees only globals, not the data or values of the one importing it.
func (r *renderer) importNames(tag string, at placed, name tree.Expression) (string, map[string]any, error) {
	file, template, err := r.loadNamed(tag, at, name)
	if err != nil {
		return "", nil, err
	}
	if slices.Contains(r.importing, file) {
		chain := strings.Join(append(r.importing, file), " imports ")
		return "", nil, r.errorAt(at, fmt.Errorf("import loop: %s", chain))
	}
	if err := r.settings.Sandbox.CheckDepth(len(r.importing)+1, "imports"); err != nil {
		return "", nil, r.errorAt(at, err)
	}
	if err := r.countIterations(1); err != nil {
		return "", nil, r.errorAt(at, err)
	}

	savedFile, savedData, savedScopes, savedImporting, savedEscaping := r.file, r.data, r.scopes, r.importing, r.escaping
	names := map[string]any{}
	r.file, r.data, r.scopes = file, nil, []map[string]any{names}
	r.importing = append(r.importing, file)
	r.escaping = r.settings.Escapes(file)
	err = r.runDefinitions(template.Body)
	r.file, r.data, r.scopes, r.importing, r.escaping = savedFile, savedData, savedScopes, savedImporting, savedEscaping
	return file, names, err
}
