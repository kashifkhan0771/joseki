// Command joseki renders and checks templates from the command line.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/kashifkhan0771/joseki"
)

const usage = `joseki renders and checks templates.

Usage:

  joseki render [flags] template         print the rendered template
  joseki check  [flags] template...      look for mistakes without rendering

Templates are named by their path inside the template folder, which is the
current folder unless -dir says otherwise. Flags come before the names.
See the flags with "joseki render -h" and "joseki check -h".
`

// Exit codes: 0 is success, 1 a problem with a template or its data,
// and 2 a mistake in how the command was called.
const (
	exitOK      = 0
	exitProblem = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run is main without the global parts, so tests can call it.
func run(arguments []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(arguments) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch command := arguments[0]; command {
	case "render":
		return runRender(arguments[1:], stdin, stdout, stderr)
	case "check":
		return runCheck(arguments[1:], stderr)
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "joseki: unknown command %q\n\n%s", command, usage)
		return exitUsage
	}
}

func runRender(arguments []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := newFlags("render", "template", stderr)
	dir := flags.String("dir", ".", "`folder` with the templates")
	dataFile := flags.String("data", "", "JSON `file` with the data, or - to read it from standard input")
	strict := flags.Bool("strict", false, "make using a missing value an error")
	noEscape := flags.Bool("no-escape", false, "never escape HTML")
	if code, stop := parseFlags(flags, arguments); stop {
		return code
	}
	if flags.NArg() != 1 {
		fmt.Fprintf(stderr, "joseki: render needs one template name, got %d (flags come first)\n", flags.NArg())
		return exitUsage
	}

	data, err := readData(*dataFile, stdin)
	if err != nil {
		return fail(stderr, err)
	}
	env := joseki.New()
	env.SetLoader(joseki.DirLoader(*dir))
	env.SetStrict(*strict)
	if *noEscape {
		env.SetAutoescape(joseki.EscapeNever)
	}

	page, err := env.Get(templateName(flags.Arg(0)))
	if err != nil {
		return fail(stderr, err)
	}
	// render to text first, so a failed render prints no half page
	text, err := page.RenderString(context.Background(), data)
	if err != nil {
		return fail(stderr, err)
	}
	if _, err := io.WriteString(stdout, text); err != nil {
		return fail(stderr, err)
	}
	return exitOK
}

func runCheck(arguments []string, stderr io.Writer) int {
	flags := newFlags("check", "template...", stderr)
	dir := flags.String("dir", ".", "`folder` with the templates")
	filters := flags.String("filters", "", "`names` of filters your program adds, separated by commas")
	tests := flags.String("tests", "", "`names` of tests your program adds, separated by commas")
	if code, stop := parseFlags(flags, arguments); stop {
		return code
	}
	if flags.NArg() == 0 {
		fmt.Fprintln(stderr, "joseki: check needs at least one template name")
		return exitUsage
	}

	env := joseki.New()
	env.SetLoader(joseki.DirLoader(*dir))
	// checking never runs these, they only need to exist
	for _, name := range splitNames(*filters) {
		env.AddFilter(name, func(input any) any { return input })
	}
	for _, name := range splitNames(*tests) {
		env.AddTest(name, func(any) bool { return true })
	}

	// a problem in a shared template would show up once for each page using it
	shown := map[string]bool{}
	show := func(problem error) {
		if text := problem.Error(); !shown[text] {
			shown[text] = true
			fmt.Fprintln(stderr, text)
		}
	}
	for _, name := range flags.Args() {
		page, err := env.Get(templateName(name))
		if err != nil {
			show(err)
			continue
		}
		for _, problem := range joseki.Check(page, nil) {
			show(problem)
		}
	}
	if len(shown) > 0 {
		return exitProblem
	}
	return exitOK
}

func newFlags(command, names string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: joseki %s [flags] %s\n", command, names)
		flags.PrintDefaults()
	}
	return flags
}

// parseFlags reads the flags. stop is true when the command must end with code.
// The flag package has printed the reason by then.
func parseFlags(flags *flag.FlagSet, arguments []string) (code int, stop bool) {
	err := flags.Parse(arguments)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return exitOK, true
	case err != nil:
		return exitUsage, true
	}
	return exitOK, false
}

func fail(stderr io.Writer, err error) int {
	text := err.Error()
	if !strings.HasPrefix(text, "joseki: ") {
		text = "joseki: " + text
	}
	fmt.Fprintln(stderr, text)
	return exitProblem
}

// templateName turns a path typed by a person into a template name:
// "./pages/home.html" is the template "pages/home.html".
func templateName(typed string) string {
	return path.Clean(filepath.ToSlash(typed))
}

func splitNames(list string) []string {
	return strings.FieldsFunc(list, func(character rune) bool { return character == ',' || character == ' ' })
}

// readData reads the JSON data. No file means no data.
func readData(file string, stdin io.Reader) (map[string]any, error) {
	var content []byte
	var err error
	switch file {
	case "":
		return nil, nil
	case "-":
		content, err = io.ReadAll(stdin)
	default:
		content, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, fmt.Errorf("read data: %w", err)
	}

	// Go reads every JSON number as a float, and then 3 would print as 3.0.
	// UseNumber keeps the text of the number, so fixNumbers can tell.
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil {
		return nil, fmt.Errorf("the data must be a JSON object: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("the data must be one JSON object, but there is more after it")
	}
	fixNumbers(data)
	return data, nil
}

// fixNumbers turns JSON numbers into int64 when whole, or float64 otherwise.
func fixNumbers(data any) any {
	switch data := data.(type) {
	case json.Number:
		if whole, err := data.Int64(); err == nil {
			return whole
		}
		number, _ := data.Float64()
		return number
	case map[string]any:
		for key, item := range data {
			data[key] = fixNumbers(item)
		}
	case []any:
		for i, item := range data {
			data[i] = fixNumbers(item)
		}
	}
	return data
}
