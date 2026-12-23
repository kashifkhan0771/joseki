// Package benchmarks compares Joseki with other template languages for Go.
// It is its own module, so Joseki itself does not depend on them.
//
//	cd benchmarks && go test -bench . -benchmem
package benchmarks

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"io"
	"strings"
	"testing"

	"github.com/CloudyKit/jet/v6"
	"github.com/flosch/pongo2/v6"
	"github.com/kashifkhan0771/joseki"
)

type user struct {
	Name   string
	Email  string
	Active bool
	Tags   []string
}

type page struct {
	Title string
	Users []user
}

// data is a page with 100 users, some with text that must be escaped.
func data() page {
	result := page{Title: "Users & friends"}
	for i := range 100 {
		result.Users = append(result.Users, user{
			Name:   fmt.Sprintf("User <%d>", i),
			Email:  fmt.Sprintf("user%d@example.com", i),
			Active: i%3 != 0,
			Tags:   []string{"go", "templates", "a & b"},
		})
	}
	return result
}

// The same page in each language: a loop, a condition, a loop inside the loop, and escaping.
const josekiSource = `<h1>{{ Title }}</h1>
{% for u in Users %}<div>{{ loop.index }} {{ u.Name }} {{ u.Email }}{% if u.Active %} active{% endif %}{% for t in u.Tags %} <i>{{ t }}</i>{% endfor %}</div>
{% endfor %}`

const pongoSource = `<h1>{{ Title }}</h1>
{% for u in Users %}<div>{{ forloop.Counter }} {{ u.Name }} {{ u.Email }}{% if u.Active %} active{% endif %}{% for t in u.Tags %} <i>{{ t }}</i>{% endfor %}</div>
{% endfor %}`

const goSource = `<h1>{{ .Title }}</h1>
{{ range $i, $u := .Users }}<div>{{ add $i 1 }} {{ $u.Name }} {{ $u.Email }}{{ if $u.Active }} active{{ end }}{{ range $u.Tags }} <i>{{ . }}</i>{{ end }}</div>
{{ end }}`

const jetSource = `<h1>{{ .Title }}</h1>
{{ range i, u := .Users }}<div>{{ i + 1 }} {{ u.Name }} {{ u.Email }}{{ if u.Active }} active{{ end }}{{ range _, t := u.Tags }} <i>{{ t }}</i>{{ end }}</div>
{{ end }}`

// engine can parse the page, and then render it many times.
type engine struct {
	name  string
	parse func() (render func(io.Writer, page) error, err error)
}

var engines = []engine{
	{"joseki", func() (func(io.Writer, page) error, error) {
		parsed, err := joseki.New().FromString(josekiSource)
		return func(out io.Writer, data page) error { return parsed.Render(context.Background(), out, data) }, err
	}},
	{"html-template", func() (func(io.Writer, page) error, error) {
		add := template.FuncMap{"add": func(a, b int) int { return a + b }}
		parsed, err := template.New("page").Funcs(add).Parse(goSource)
		return func(out io.Writer, data page) error { return parsed.Execute(out, data) }, err
	}},
	{"pongo2", func() (func(io.Writer, page) error, error) {
		parsed, err := pongo2.FromString(pongoSource)
		return func(out io.Writer, data page) error {
			return parsed.ExecuteWriterUnbuffered(pongo2.Context{"Title": data.Title, "Users": data.Users}, out)
		}, err
	}},
	{"jet", func() (func(io.Writer, page) error, error) {
		loader := jet.NewInMemLoader()
		loader.Set("page.html", jetSource)
		parsed, err := jet.NewSet(loader).GetTemplate("page.html")
		return func(out io.Writer, data page) error { return parsed.Execute(out, nil, data) }, err
	}},
}

// The comparison is only fair when every engine writes the same page.
func TestSamePage(t *testing.T) {
	var want string
	for _, engine := range engines {
		render, err := engine.parse()
		if err != nil {
			t.Fatalf("%s: %v", engine.name, err)
		}
		var out bytes.Buffer
		if err := render(&out, data()); err != nil {
			t.Fatalf("%s: %v", engine.name, err)
		}
		// the same characters can be escaped in more than one way
		got := strings.NewReplacer("&#34;", "&quot;").Replace(out.String())
		if want == "" {
			want = got
		}
		if got != want {
			t.Errorf("%s writes another page:\n%.300s\nwant:\n%.300s", engine.name, got, want)
		}
	}
}

func BenchmarkRender(b *testing.B) {
	for _, engine := range engines {
		b.Run(engine.name, func(b *testing.B) {
			render, err := engine.parse()
			if err != nil {
				b.Fatal(err)
			}
			data := data()
			b.ReportAllocs()
			for b.Loop() {
				if err := render(io.Discard, data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkParse(b *testing.B) {
	for _, engine := range engines {
		b.Run(engine.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := engine.parse(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
