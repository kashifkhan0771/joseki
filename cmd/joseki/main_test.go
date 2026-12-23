package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"page.html":     "{{ name }} {{ count }} {{ price }} {% include 'sub/part.html' %}",
		"sub/part.html": "{{ missing }}part",
		"bad.html":      "{% include 'nope.html' %}{{ x | shout }}{% if x is loud %}{% endif %}",
		"broken.html":   "{% if %}",
		"data.json":     `{"name": "<b>", "count": 3, "price": 1.5}`,
		"list.json":     `[1]`,
		"two.json":      `{} {}`,
	}
	for name, content := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data := filepath.Join(dir, "data.json")

	tests := []struct {
		name      string
		arguments []string
		stdin     string
		code      int
		stdout    string // the whole output
		stderr    string // a part of it
	}{
		{"render", []string{"render", "-dir", dir, "-data", data, "page.html"}, "", 0, "&lt;b&gt; 3 1.5 part", ""},
		{"render with data from stdin", []string{"render", "-dir", dir, "-data", "-", "./page.html"}, `{"name": "Ann"}`, 0, "Ann   part", ""},
		{"render without data", []string{"render", "-dir", dir, "sub/part.html"}, "", 0, "part", ""},
		{"render without escaping", []string{"render", "-dir", dir, "-no-escape", "-data", data, "page.html"}, "", 0, "<b> 3 1.5 part", ""},
		{"strict prints no half page", []string{"render", "-dir", dir, "-strict", "-data", data, "page.html"}, "", 1, "", `joseki: sub/part.html, line 1, column 4: "missing" is undefined`},
		{"template not found", []string{"render", "-dir", dir, "no.html"}, "", 1, "", `joseki: load "no.html"`},
		{"template outside the folder", []string{"render", "-dir", filepath.Join(dir, "sub"), "../page.html"}, "", 1, "", "invalid"},
		{"data is a list", []string{"render", "-dir", dir, "-data", filepath.Join(dir, "list.json"), "page.html"}, "", 1, "", "the data must be a JSON object"},
		{"more than one object", []string{"render", "-dir", dir, "-data", filepath.Join(dir, "two.json"), "page.html"}, "", 1, "", "there is more after it"},
		{"no data file", []string{"render", "-dir", dir, "-data", "none.json", "page.html"}, "", 1, "", "joseki: read data"},
		{"two templates", []string{"render", "a", "b"}, "", 2, "", "needs one template name, got 2"},

		{"check", []string{"check", "-dir", dir, "page.html", "sub/part.html"}, "", 0, "", ""},
		{"check finds problems", []string{"check", "-dir", dir, "page.html", "bad.html", "broken.html"}, "", 1, "", `unknown filter "shout"`},
		{"check goes on after a broken template", []string{"check", "-dir", dir, "broken.html", "bad.html"}, "", 1, "", `template "nope.html" not found`},
		{"check with own filters", []string{"check", "-dir", dir, "-filters", "a, shout", "-tests", "loud", "bad.html"}, "", 1, "", `bad.html, line 1, column 1: template "nope.html" not found`},
		{"check without names", []string{"check"}, "", 2, "", "at least one template name"},

		{"no command", nil, "", 2, "", "Usage:"},
		{"unknown command", []string{"paint"}, "", 2, "", `unknown command "paint"`},
		{"unknown flag", []string{"check", "-nope"}, "", 2, "", "-nope"},
		{"help", []string{"help"}, "", 0, usage, ""},
		{"command help", []string{"render", "-h"}, "", 0, "", "Usage: joseki render [flags] template"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(test.arguments, strings.NewReader(test.stdin), &stdout, &stderr)
			if code != test.code || stdout.String() != test.stdout || !strings.Contains(stderr.String(), test.stderr) {
				t.Errorf("got code %d, output %q, errors:\n%s", code, &stdout, &stderr)
			}
			if test.code == 0 && test.stderr == "" && stderr.Len() > 0 {
				t.Errorf("unexpected errors: %s", &stderr)
			}
		})
	}
}
