package joseki

import (
	"context"
	"io"
	"strings"

	"github.com/kashifkhan0771/joseki/render"
	"github.com/kashifkhan0771/joseki/tree"
)

// Template is a parsed template, ready to render many times.
type Template struct {
	env    *Env
	name   string
	source string
	parsed *tree.Template
}

// Render writes the template to out, using data for its values.
// data is usually a map[string]any or a struct.
// ctx can stop a long render early, for example with a timeout.
func (t *Template) Render(ctx context.Context, out io.Writer, data any) error {
	err := render.Run(ctx, out, t.parsed, data, t.settings())
	return t.env.toError(t, err)
}

// settings are what rendering and checking need to know from the Env.
func (t *Template) settings() render.Settings {
	return render.Settings{
		Filters: t.env.filters,
		Tests:   t.env.tests,
		Globals: t.env.globals,
		Escapes: t.env.escapes,
		Strict:  t.env.strict,
		Sandbox: t.env.sandbox,
		File:    t.name,
		Load:    t.env.loadParsed,
	}
}

// RenderString renders the template and returns the result as a string.
func (t *Template) RenderString(ctx context.Context, data any) (string, error) {
	var result strings.Builder
	if err := t.Render(ctx, &result, data); err != nil {
		return "", err
	}
	return result.String(), nil
}
