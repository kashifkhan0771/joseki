package joseki

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// getAndRender loads a template by name from env and renders it with data.
func getAndRender(t *testing.T, env *Env, name string, data any) string {
	t.Helper()
	page, err := env.Get(name)
	if err != nil {
		t.Fatalf("Get(%q): %v", name, err)
	}
	text, err := page.RenderString(context.Background(), data)
	if err != nil {
		t.Fatalf("render %q: %v", name, err)
	}
	return text
}

func TestLoaders(t *testing.T) {
	// one folder on disk, used by DirLoader
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pages", "home.html"), []byte("Hi {{ name }}"), 0o644); err != nil {
		t.Fatal(err)
	}

	loaders := map[string]Loader{
		"dir": DirLoader(dir),
		"fs":  FSLoader(fstest.MapFS{"pages/home.html": {Data: []byte("Hi {{ name }}")}}),
		"map": MapLoader(map[string]string{"pages/home.html": "Hi {{ name }}"}),
	}
	for loaderName, loader := range loaders {
		t.Run(loaderName, func(t *testing.T) {
			env := New()
			env.SetLoader(loader)

			text := getAndRender(t, env, "pages/home.html", map[string]any{"name": "Ann"})
			if text != "Hi Ann" {
				t.Errorf("got %q, want %q", text, "Hi Ann")
			}

			// a missing template is fs.ErrNotExist for every loader
			_, err := env.Get("missing.html")
			if !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("missing template: got %v, want fs.ErrNotExist", err)
			}
			if err != nil && !strings.Contains(err.Error(), `"missing.html"`) {
				t.Errorf("error %q does not name the template", err)
			}
		})
	}
}

func TestLoadersRefuseNamesOutsideTheFolder(t *testing.T) {
	// put a secret next to the template folder, not inside it
	parent := t.TempDir()
	templates := filepath.Join(parent, "templates")
	if err := os.Mkdir(templates, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("password"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := New()
	env.SetLoader(DirLoader(templates))
	for _, name := range []string{"../secret.txt", "/etc/passwd", "a/../../secret.txt"} {
		if _, err := env.Get(name); err == nil {
			t.Errorf("Get(%q) worked, want an error", name)
		}
	}
}

func TestGetKeepsTemplates(t *testing.T) {
	source := map[string]string{"a.html": "A"}
	env := New()
	env.SetLoader(MapLoader(source))

	first, err := env.Get("a.html")
	if err != nil {
		t.Fatal(err)
	}
	second, err := env.Get("a.html")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Error("Get returned a new template the second time, want the same one")
	}

	// MapLoader keeps its own copy, so this change is not seen
	source["b.html"] = "B"
	if _, err := env.Get("b.html"); err == nil {
		t.Error("MapLoader saw a template added to the map after it was made")
	}

	// a new loader drops templates kept from the old one
	env.SetLoader(MapLoader(map[string]string{"a.html": "new A"}))
	if text := getAndRender(t, env, "a.html", nil); text != "new A" {
		t.Errorf("after SetLoader: got %q, want %q", text, "new A")
	}
}

func TestGetErrors(t *testing.T) {
	// no loader set
	_, err := New().Get("a.html")
	if err == nil || !strings.Contains(err.Error(), "no loader set") {
		t.Errorf("no loader: got %v, want a no loader set error", err)
	}

	// a parse error names the file, and the bad template is not kept,
	// so fixing the source and asking again works
	files := fstest.MapFS{"bad.html": {Data: []byte("{% if x %}oops")}}
	env := New()
	env.SetLoader(FSLoader(files))
	_, err = env.Get("bad.html")
	var templateError *Error
	if !errors.As(err, &templateError) || templateError.File != "bad.html" {
		t.Fatalf("parse error: got %v, want a *joseki.Error for bad.html", err)
	}
	files["bad.html"] = &fstest.MapFile{Data: []byte("fixed")}
	if text := getAndRender(t, env, "bad.html", nil); text != "fixed" {
		t.Errorf("after fix: got %q, want %q", text, "fixed")
	}

	// a render error names the file too
	files["broken.html"] = &fstest.MapFile{Data: []byte("{{ 1 / 0 }}")}
	page, err := env.Get("broken.html")
	if err != nil {
		t.Fatal(err)
	}
	_, err = page.RenderString(context.Background(), nil)
	if !errors.As(err, &templateError) || templateError.File != "broken.html" {
		t.Errorf("render error: got %v, want a *joseki.Error for broken.html", err)
	}
}

func TestGetFromManyGoroutines(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{"a.html": "A{{ n }}"}))

	// every goroutine must get the very same template
	results := make([]*Template, 20)
	var wait sync.WaitGroup
	for i := range results {
		wait.Go(func() {
			page, err := env.Get("a.html")
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = page
		})
	}
	wait.Wait()
	for i, page := range results {
		if page != results[0] {
			t.Errorf("goroutine %d got a different template", i)
		}
	}
}

func TestIncludeErrors(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"page.html":    "{% include \"card.html\" %}",
		"card.html":    "\n{{ fail() }}",
		"missing.html": "{% include \"nothing.html\" %}",
	}))
	failure := errors.New("card failed")
	env.AddGlobal("fail", func() (string, error) { return "", failure })

	// an error inside an included template names that file and its line,
	// and the Go error inside can still be found
	page, err := env.Get("page.html")
	if err != nil {
		t.Fatal(err)
	}
	_, err = page.RenderString(context.Background(), nil)
	var templateError *Error
	if !errors.As(err, &templateError) || templateError.File != "card.html" || templateError.Line != 2 {
		t.Errorf("got %v, want an error in card.html on line 2", err)
	}
	if !errors.Is(err, failure) {
		t.Errorf("got %v, want it to hold the Go error", err)
	}

	// a missing included template can be checked with fs.ErrNotExist
	page, err = env.Get("missing.html")
	if err != nil {
		t.Fatal(err)
	}
	_, err = page.RenderString(context.Background(), nil)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v, want fs.ErrNotExist", err)
	}
}

func TestIncludeFromManyGoroutines(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"page.html": "{% for n in numbers %}{% include \"item.html\" %}{% endfor %}",
		"item.html": "[{{ n }}]",
	}))

	// many renders at once, each loading and using the same included template
	var wait sync.WaitGroup
	for range 20 {
		wait.Go(func() {
			page, err := env.Get("page.html")
			if err != nil {
				t.Error(err)
				return
			}
			text, err := page.RenderString(context.Background(), map[string]any{"numbers": []int{1, 2}})
			if err != nil || text != "[1][2]" {
				t.Errorf("got %q, %v, want %q", text, err, "[1][2]")
			}
		})
	}
	wait.Wait()
}

func TestExtendsFromManyGoroutines(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"base.html": "<{% block body %}base{% endblock %}>",
		"page.html": "{% extends \"base.html\" %}{% block body %}{{ super() }} {{ n }}{% endblock %}",
	}))

	// many renders at once, sharing the same parsed page and base
	var wait sync.WaitGroup
	for n := range 20 {
		wait.Go(func() {
			page, err := env.Get("page.html")
			if err != nil {
				t.Error(err)
				return
			}
			want := fmt.Sprintf("<base %d>", n)
			text, err := page.RenderString(context.Background(), map[string]any{"n": n})
			if err != nil || text != want {
				t.Errorf("got %q, %v, want %q", text, err, want)
			}
		})
	}
	wait.Wait()
}

func TestMacrosFromManyGoroutines(t *testing.T) {
	env := New()
	env.SetLoader(MapLoader(map[string]string{
		"kit.html":  "{% macro tag(x) %}<{{ x }}>{% endmacro %}",
		"page.html": "{% from \"kit.html\" import tag %}{% macro two(x) %}{{ tag(x) }}{{ tag(x) }}{% endmacro %}{{ two(n) }}",
	}))

	// many renders at once, sharing the same parsed macros
	var wait sync.WaitGroup
	for n := range 20 {
		wait.Go(func() {
			page, err := env.Get("page.html")
			if err != nil {
				t.Error(err)
				return
			}
			want := fmt.Sprintf("<%d><%d>", n, n)
			text, err := page.RenderString(context.Background(), map[string]any{"n": n})
			if err != nil || text != want {
				t.Errorf("got %q, %v, want %q", text, err, want)
			}
		})
	}
	wait.Wait()
}

func TestContextStopsMacros(t *testing.T) {
	// each call makes two more, so this would run for years without the check
	page, err := New().FromString("{% macro f(n) %}{% if n %}{{ f(n - 1) }}{{ f(n - 1) }}{% endif %}{% endmacro %}{{ f(100) }}")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := page.RenderString(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want context.DeadlineExceeded", err)
	}
}
