package joseki

import (
	"reflect"

	"github.com/kashifkhan0771/joseki/check"
)

// Check looks for mistakes in a template without rendering it. It also checks
// the templates it extends, includes and imports by a fixed name.
//
// data is the type of the value you will pass to Render:
//
//	for _, problem := range joseki.Check(page, reflect.TypeOf(PageData{})) {
//		fmt.Println(problem)
//	}
//
// It finds names, fields and methods that don't exist, unknown filters and
// tests, templates that can't be found, wrong macro arguments, and loops over
// things that can't be looped over. Add filters, tests, globals and the loader
// to the Env first, the same as before rendering.
//
// What is in a map[string]any or another interface can't be known, so nothing
// is reported about it. With a nil data, names are not checked at all.
// At most 100 problems are returned.
func Check(t *Template, data reflect.Type) []*Error {
	var problems []*Error
	for _, problem := range check.Template(t.parsed, data, t.settings()) {
		// a tree.Error always becomes an *Error
		problems = append(problems, t.env.toError(t, problem).(*Error))
	}
	return problems
}
