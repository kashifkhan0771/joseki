package token

import (
	"fmt"
	"strings"
	"testing"
)

// describe writes tokens as "Kind:Value" so test cases stay easy to read.
// EOF is left out because every result ends with it.
func describe(tokens []Token) string {
	var parts []string
	for _, token := range tokens {
		if token.Kind != EOF {
			parts = append(parts, fmt.Sprintf("%s:%s", token.Kind, token.Value))
		}
	}
	return strings.Join(parts, " ")
}

func TestSplit(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"empty", "", ""},
		{"text only", "hello", "Text:hello"},
		{"output", "Hi {{ name }}!", "Text:Hi  PrintStart:{{ Name:name PrintEnd:}} Text:!"},
		{"block", "{% if a %}x{% endif %}", "TagStart:{% Name:if Name:a TagEnd:%} Text:x TagStart:{% Name:endif TagEnd:%}"},
		{"comment dropped", "a{# note #}b", "Text:a Text:b"},
		{"lone brace is text", "a { b }", "Text:a { b }"},
		{"numbers", "{{ 1 2.5 }}", "PrintStart:{{ Integer:1 Float:2.5 PrintEnd:}}"},
		{"index after dot stays int", "{{ a.0.1 }}", "PrintStart:{{ Name:a Operator:. Integer:0 Operator:. Integer:1 PrintEnd:}}"},
		{"strings", `{{ "a\"b" 'c\n' }}`, "PrintStart:{{ String:a\"b String:c\n PrintEnd:}}"},
		{"two char operators", "{{ a==b!=c<=d>=e//f**g }}", "PrintStart:{{ Name:a Operator:== Name:b Operator:!= Name:c Operator:<= Name:d Operator:>= Name:e Operator:// Name:f Operator:** Name:g PrintEnd:}}"},
		{"filter", "{{ x|upper }}", "PrintStart:{{ Name:x Operator:| Name:upper PrintEnd:}}"},
		{"minus is not trim", "{{ a - 1 }}", "PrintStart:{{ Name:a Operator:- Integer:1 PrintEnd:}}"},

		// whitespace control
		{"trim left", "a  \n {{- x }}", "Text:a PrintStart:{{ Name:x PrintEnd:}}"},
		{"trim right", "{{ x -}} \n b", "PrintStart:{{ Name:x PrintEnd:}} Text:b"},
		{"trim block", "a {%- if x -%} b", "Text:a TagStart:{% Name:if Name:x TagEnd:%} Text:b"},
		{"trim comment", "a {#- c -#} b", "Text:a Text:b"},
		{"trim to nothing", "{{ x -}}   {{- y }}", "PrintStart:{{ Name:x PrintEnd:}} PrintStart:{{ Name:y PrintEnd:}}"},

		// raw blocks
		{"raw", "{% raw %}{{ x }}{% if %}{% endraw %}", "Text:{{ x }}{% if %}"},
		{"raw trim", "a {%- raw -%} {{ x }} {%- endraw -%} b", "Text:a Text:{{ x }} Text:b"},
		{"empty raw", "{% raw %}{% endraw %}", ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tokens, err := Split(test.source)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := describe(tokens); got != test.want {
				t.Errorf("\n got: %s\nwant: %s", got, test.want)
			}
		})
	}
}

func TestSplitPositions(t *testing.T) {
	tokens, err := Split("ab\n  {{ x + 1 }}\né{{ y }}")
	if err != nil {
		t.Fatal(err)
	}

	// columns count characters, not bytes, so "é" is one column wide
	want := "ab\n  @1:1 {{@2:3 x@2:6 +@2:8 1@2:10 }}@2:12 \né@2:14 {{@3:2 y@3:5 }}@3:7 @3:9"
	var parts []string
	for _, found := range tokens {
		parts = append(parts, fmt.Sprintf("%s@%d:%d", found.Value, found.Line, found.Column))
	}
	if got := strings.Join(parts, " "); got != want {
		t.Errorf("\n got: %q\nwant: %q", got, want)
	}
}

func TestSplitErrors(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   string
	}{
		{"open output", "a {{ x", "line 1, column 3: tag is not closed, missing }}"},
		{"open block", "{% if x", "line 1, column 1: tag is not closed, missing %}"},
		{"open comment", "\n{# hi", "line 2, column 1: comment is not closed, missing #}"},
		{"open string", "{{ 'abc }}", "line 1, column 4: string is not closed"},
		{"bad character", "{{ a ? b }}", `line 1, column 6: unexpected character '?'`},
		{"open raw", "{% raw %}abc", "line 1, column 1: raw block is not closed, missing {% endraw %}"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Split(test.source)
			if err == nil {
				t.Fatal("expected an error, got none")
			}
			if err.Error() != test.want {
				t.Errorf("\n got: %s\nwant: %s", err, test.want)
			}
		})
	}
}

// FuzzSplit makes sure no input can make the splitter panic,
// and that a good result always ends with EOF.
func FuzzSplit(f *testing.F) {
	seeds := []string{"", "{{", "{%", "{#", "{{-", "a {{ x | f(1, 'b') }} c", "{% raw %}{{", "{{ \"\\", "{{ é }}"}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, source string) {
		tokens, err := Split(source)
		if err == nil && (len(tokens) == 0 || tokens[len(tokens)-1].Kind != EOF) {
			t.Fatalf("tokens do not end with EOF for %q", source)
		}
	})
}
