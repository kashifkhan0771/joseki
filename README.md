# Joseki

A Jinja-style template language for Go.

Templates are read at run time, so they can come from files, a database or
user input. The syntax will feel familiar if you know Jinja, Django, Nunjucks
or Twig. The core has no dependencies outside the Go standard library.

> **Status:** early work. Everything below works and is tested, but few
> programs have used it yet. The API may change.

## Example

```go
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/kashifkhan0771/joseki"
)

type User struct {
	Name  string
	Admin bool
	Tags  []string
}

func main() {
	env := joseki.New()
	env.AddFilter("repeat", strings.Repeat)

	page, err := env.FromString(`Hi {{ user.name | title }}!
{% for tag in user.tags %}{{ loop.index }}. {{ tag }}
{% else %}No tags.
{% endfor %}`)
	if err != nil {
		panic(err)
	}

	text, err := page.RenderString(context.Background(), map[string]any{
		"user": User{Name: "ann lee", Tags: []string{"go", "templates"}},
	})
	if err != nil {
		panic(err)
	}
	fmt.Print(text)
}
```

Output:

```
Hi Ann Lee!
1. go
2. templates
```

## What works today

```jinja
{# comments #}
{{ user.name | upper }}            {{ items[0] }}  {{ items[1:3] }}  {{ user.greet("hi") }}
{{ price * qty | round(2) }}       {{ "yes" if ok else "no" }}

{% if a %}...{% elif b %}...{% else %}...{% endif %}

{% for item in items if item.active %}
  {{ loop.index }} {{ loop.cycle("odd", "even") }} {{ item.title }}
{% else %}
  No items.
{% endfor %}

{% for key, value in some_map %}...{% endfor %}

{% set total = 0 %}

{% include "card.html" %}                     {# needs a loader, see below #}
{% include page ~ ".html" %}                  {# the name can be any value #}
{% include ["custom.html", "default.html"] %} {# the first one found #}
{% include "ad.html" ignore missing %}        {# nothing if not found #}
{% include "footer.html" without context %}   {# sees only globals #}

{% autoescape false %}...{% endautoescape %}  {# see "HTML escaping" #}

{% raw %}{{ not parsed }}{% endraw %}
{%- trims whitespace -%}
```

**Template inheritance** lets pages share a layout. The parent marks the parts
a page can fill in, and `super()` gives the parent's version:

```jinja
{# base.html #}
<title>{% block title %}My site{% endblock %}</title>
{% block content %}{% endblock %}

{# home.html #}
{% extends "base.html" %}
{% block title %}Home - {{ super() }}{% endblock %}
{% block content %}Welcome!{% endblock content %}
```

A page that extends another shows only its blocks. Text outside them is
ignored, but `set`, `macro`, `import` and `from` tags outside them still run,
and the blocks and the parent can use what they define.

**Macros** are reusable pieces with arguments. They can live in their own file:

```jinja
{# forms.html #}
{% macro button(label, kind="primary") %}<button class="{{ kind }}">{{ label }}</button>{% endmacro %}

{# page.html #}
{% import "forms.html" as forms %}
{{ forms.button("Save") }}

{% from "forms.html" import button as b %}
{{ b("Delete", kind="danger") }}
```

An imported file sees only globals and its own values, not the page's data,
and its text is not shown. Pass what a macro needs as arguments.

**Expressions:** strings, numbers, `true`/`false`/`none`, lists, maps,
`. [] ()` access and calls, `+ - * / // % **`, `~` (join as text),
`== != < > <= >=`, `in`, `not in`, `and`, `or`, `not`, `a if b else c`.

**Loop variables:** `loop.index`, `index0`, `revindex`, `revindex0`,
`first`, `last`, `length`, `previtem`, `nextitem`, `cycle(...)`.

**Filters:** `date`, `default` (`d`), `escape` (`e`), `first`, `float`, `int`, `join`, `last`,
`length`, `list`, `lower`, `replace`, `reverse`, `round`, `safe`, `sort`, `string`,
`title`, `trim`, `truncate`, `upper`, `urlencode`.

`date` takes a Go time, or text like `2026-12-23` or `2026-12-23T15:04:05Z`. The
format has the same codes as Python's strftime: `{{ post.created | date("%-d %B %Y") }}`
gives `5 March 2026`. Without a format it gives `2026-03-05`. The codes are
`%Y %y %m %B %b %d %e %j %A %a %H %I %p %M %S %Z %z %F %T %%`, and a `-` as in
`%-d` leaves out the leading zero of a day, month, hour, minute or second.

**Tests:** `boolean`, `defined`, `divisibleby`, `even`, `false`, `float`,
`integer`, `iterable`, `lower`, `mapping`, `none`, `number`, `odd`,
`sequence`, `string`, `true`, `undefined`, `upper`.

## HTML escaping

Values printed with `{{ }}` are escaped, so text from a user can't add HTML to
the page. `<` becomes `&lt;`, and the same for `>`, `&`, `'` and `"`. Text
written in the template itself is never changed.

This is on for templates named `.html`, `.htm` or `.xml`, and for templates
made with `FromString`, which have no name to go by. Change it with:

```go
env.SetAutoescape(joseki.EscapeNever) // output is not HTML
env.SetAutoescape(func(name string) bool { return strings.HasSuffix(name, ".tmpl") })
```

To print HTML you trust, mark it as safe:

```jinja
{{ article.body | safe }}
{% autoescape false %}{{ article.body }}{% endautoescape %}
```

Go code can return or pass a `joseki.SafeString` instead. Never mark text a
user typed as safe.

- Macros and `super()` give safe text when they escaped their values, so
  nothing is escaped twice.
- Joining safe and plain text with `~`, `+` or `join` escapes the plain part.
- Filters that change text, like `upper` or `replace`, give plain text back.
  Put them before `safe`.
- An include, block or macro is escaped when its own file asks for it, or when
  the place using it does. A `.txt` template included in an HTML page is
  escaped too. For the same reason, put `{% autoescape false %}` inside a block
  or macro, not around it.

> **Escaping covers HTML text and attributes in quotes only.** It does not make
> a value safe inside `<script>` or `<style>`, in an attribute without quotes,
> or as a link that could start with `javascript:`.

## Go API

```go
env := joseki.New()
env.AddFilter("slugify", func(s string) string { ... }) // any Go function
env.AddTest("short", func(s string) bool { return len(s) < 4 })
env.AddGlobal("site", siteConfig)

page, err := env.FromString("Hello {{ name }}")
err = page.Render(ctx, w, data)            // w is an io.Writer
text, err := page.RenderString(ctx, data)
```

- Add filters, tests, globals and the loader before rendering. Rendering a template
  from many goroutines at once is safe.
- `ctx` is checked in loops, so a timeout or cancel stops a long render.

### Errors

Errors are `*joseki.Error`, with `File`, `Line`, `Column`, `Message` and
`Snippet`. Printed, they show the line and the place:

```
page.html, line 2, column 14: unknown filter "nope"
  2 | <p>{{ name | nope }}</p>
    |              ^
```

An error returned by your Go function can be found with `errors.Is`.
The snippet shows template source, so log errors, and don't show them to
visitors.

A missing value prints as empty text. To catch misspelled names, turn on
strict mode, where using a missing value is an error:

```go
env.SetStrict(true)
```

For a value that may be missing, use `{% if name is defined %}` or
`{{ name | default("guest") }}`. An inline `if` with no `else` also needs one:
`{{ "x" if ok else "" }}`.

### Loading templates by name

```go
env.SetLoader(joseki.DirLoader("templates"))     // files in a folder
env.SetLoader(joseki.FSLoader(embeddedFiles))    // any fs.FS, like embed.FS
env.SetLoader(joseki.MapLoader(map[string]string{"home.html": "Hi {{ name }}"}))

page, err := env.Get("pages/home.html")
```

- `Get` parses a template once and keeps it, so later calls are fast and
  return the same `*Template`. A template that fails to parse is not kept.
- Names use `/`. Names that leave the folder, like `../secret`, are refused.
- A missing template gives an error that matches `errors.Is(err, fs.ErrNotExist)`.
- Write your own loader by giving a type a `Load(name string) (string, error)` method.
- An included template sees the same data and values as the place it is
  included from. Its own `{% set %}` values stay inside it. An error inside
  it names that file. A template that includes itself, directly or through
  others, is an `include loop` error.

### Templates you don't trust

When templates come from users, put limits on them:

```go
env.SetSandbox(joseki.Sandbox{
	MaxLoopIterations: 10_000,  // loop rounds in one render, all loops together
	MaxRecursionDepth: 50,      // macro calls or includes inside each other
	MaxOutputBytes:    1 << 20, // text written, and each text or list built
	AllowMethods:      false,   // calling methods on Go values
})

ctx, cancel := context.WithTimeout(ctx, time.Second)
defer cancel()
err := page.Render(ctx, w, data)
if errors.Is(err, joseki.ErrSandbox) { ... } // stopped by a limit
```

These are also the defaults: `joseki.Sandbox{}` gives the same limits.
Macro calls, blocks, includes and imports count as loop rounds too.

What the sandbox does not do:

- **Time:** always pass a `ctx` with a timeout, as above.
- **Template size:** parsing is not limited. Refuse very big templates before
  you give them to Joseki. Each variable can be as big as `MaxOutputBytes`, so
  a big template can also use a lot of memory.
- **Your data:** a template can read every exported field of the data you pass,
  and call functions in it. Printing a value still calls its `String` or
  `Error` method. Pass only what the author of the template may see.
- **Your code:** functions, filters and tests you add run without limits.
- **Other templates:** a template can include any name your loader can load.
- **HTML:** the author of a template can write any HTML, scripts too.
  Escaping protects the page from the data, not from the template.

A render that is stopped may already have written a part of the page.

### Finding mistakes early

`Check` looks for mistakes without rendering, given the Go type of the data. A
test that checks every page is a good place for it:

```go
for _, problem := range joseki.Check(page, reflect.TypeOf(PageData{})) {
	t.Error(problem) // page.html, line 3, column 9: main.User has no "nmae"
}
```

It finds names, fields and methods that don't exist, unknown filters and tests,
missing templates, blocks no parent has, wrong macro arguments, and loops over
things that can't be looped over. It follows templates that are extended,
included or imported by a fixed name.

It says nothing about what it can't know, like the values in a
`map[string]any`, so a clean check is not a promise. A name used only inside
`{% if name is defined %}` is fine. With `nil` as the type, names are not checked.

## Command line

```
go install github.com/kashifkhan0771/joseki/cmd/joseki@latest

joseki render -dir templates -data page.json home.html
joseki check -dir templates -filters slugify home.html pages/about.html
```

`render` reads its data from a JSON file, or from standard input with `-data -`.
It also has `-strict` and `-no-escape`. `check` can't know your Go types, so it
finds everything `Check` does except wrong names. Tell it about filters and
tests your program adds with `-filters` and `-tests`. The exit code is 1 when
there is a problem.

## Lua extensions

Filters, tests and globals can also be written in Lua, and changed while the
program runs. This is a module of its own, so you get its dependency only when
you use it:

```lua
-- extensions.lua
function filters.slugify(text)
  return (text:lower():gsub("[^a-z0-9]+", "-"))
end
function filters.bold(text) return safe("<b>" .. text .. "</b>") end
function tests.short(text) return #text < 4 end
function globals.add(a, b) return a + b end
```

```go
import "github.com/kashifkhan0771/joseki/lua"

source, err := os.ReadFile("extensions.lua")
script, err := lua.New("extensions.lua", string(source), lua.Options{})
script.AddTo(env)

err = script.Reload(newSource) // later, also while templates are rendering
```

- **Values:** lists and maps become tables, as copies. Other Go values stay as
  they are, and a script can read their fields: `user.name`. A table with the
  keys 1, 2, 3 and so on comes back as a list, and any other as a map.
- **Numbers:** Lua has one kind, so `2.0` comes back as `2`, and whole numbers over
  2^53 are not exact.
- **HTML:** text from Lua is escaped like any other. `safe(text)` marks HTML you
  trust, so escape what a user typed before you put it in there.
- **Limits:** each call can take 1,000,000 steps, ask for 64 MiB of memory and
  run for one second. Change these in `lua.Options`. The memory is an estimate.
  An error from a limit matches `errors.Is(err, lua.ErrLimit)`.
- **Sandbox:** scripts have the `string`, `table` and `math` functions, but
  nothing that reaches files, the network or other code: no `os`, `io`, `debug`,
  `require` or `load`. Methods of Go values are off, unless you set `AllowMethods`.
- **Variables:** a call may run in another copy of the script, so don't keep
  values from one call to the next.
- **Reload:** new function names, and globals that are not functions, need
  `AddTo` again, before rendering starts.

## Speed

A page with 100 users, two loops and escaped values, on an Apple M3 Pro:

| | Render | Parse |
|---|---|---|
| Jet | 86 µs | 20 µs |
| pongo2 | 145 µs | 6 µs |
| **Joseki** | 154 µs | 4 µs |
| `html/template` | 231 µs | 6 µs |

Run them with `cd benchmarks && go test -bench . -benchmem`. Every engine writes the
same page there, but one page says little about yours.

## How Go data is read

- **Structs:** for `user.name`, Joseki looks for a field tagged
  `joseki:"name"`, then a field or method named `name`, then `Name`, then `NAME`.
  The last one is for Go names like `URL` and `ID`: `link.url` and `user.id` work.
  A name with such a part inside, like `HomeURL`, is `user.homeURL`.
  Methods with no arguments are called. Methods with arguments can be called
  from the template: `{{ user.greet("hi") }}`. The sandbox turns methods off.
- **Maps:** `m.key` and `m["key"]`. Other key types work with `m[1]`.
- **Lists and strings:** `items[0]`, `items[-1]`, slices, loops, `length`.
- **Times:** `time.Time` values can be compared and sorted.
- **True or false:** `nil`, missing values, `false`, zero numbers, and empty
  strings, lists and maps are false. Everything else is true.
- **Missing values** print as empty text, or are errors in strict mode.

## Differences from Jinja

- `none` and missing values print as empty text (Jinja prints `None`).
- `true`/`false` print in lower case, and lists print Go style: `[1 2]`.
- `for key, value in map` works on maps directly (Jinja needs `.items()`).
  Map keys are always looped in sorted order.
- Very large whole numbers wrap around instead of growing without limit.
- Go functions take plain arguments only. Named arguments
  (`truncate(length=5)`) work with macros, built-in filters and tests.
- Escaping is on by default. In an include, block or macro it also depends on
  the place using it, not only on the file name.
- `{% autoescape %}` takes only `true` or `false`, and a `{% set %}` inside it
  is still there after it.
- Strict mode checks a value as soon as it is used, also in `{% set %}`, as an
  argument, and before `is none`. Jinja waits until it is printed or compared.
- `{% extends %}` must come first in the template. Its name is one string, not a list.
- Blocks see the loop variables around them, without `scoped`.
- In a page that extends another, and in an imported file, only `set`, `macro`,
  `import` and `from` tags outside blocks run. Inside an `{% if %}` there,
  they do not.
- A macro argument with a missing value uses its default, the same as one that
  is not given.
- Importing a name that does not exist is an error.
- Macro calls can be at most 1000 deep, and so can tags and brackets inside
  each other.
- A `{% block %}` can't be inside a `{% macro %}`.
- Not supported yet: `{% call %}`, `import ... with context`, tuples, `{% set %}...{% endset %}`, `recursive` loops,
  and test arguments without parentheses (`is divisibleby 3`).

## Testing

```
go test ./...
cd lua && go test ./...
cd benchmarks && go test ./...
```

`lua` and `benchmarks` are modules of their own, so the first line does not run them.

Most behavior is covered by data-driven cases in `testdata/spec/*.json`.
Each case has a template, optional data, and the expected output or error.
The full text of errors is in `testdata/errors/*.golden`. To write those files
again after a change, run `go test -run TestErrorText -update .`

## License

MIT, see [LICENSE](LICENSE).
