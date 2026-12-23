package filters

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/value"
)

// Filters that work on text.

func upper(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	return strings.ToUpper(value.ToString(input)), nil
}

func lower(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	return strings.ToLower(value.ToString(input)), nil
}

// title makes the first letter of each word upper case and the rest lower case.
// A new word starts after a space or one of - ( { [ <, the same as Jinja.
func title(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	var result strings.Builder
	startOfWord := true
	for _, character := range value.ToString(input) {
		if startOfWord {
			result.WriteRune(unicode.ToUpper(character))
		} else {
			result.WriteRune(unicode.ToLower(character))
		}
		startOfWord = unicode.IsSpace(character) || strings.ContainsRune("-({[<", character)
	}
	return result.String(), nil
}

// escapeFilter escapes text for HTML, and marks it safe so it is escaped only once.
func escapeFilter(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	return value.Escape(input), nil
}

// safe marks text as HTML that needs no escaping.
func safe(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	return escape.SafeString(value.ToString(input)), nil
}

// The filters below give back plain text, even when the input is safe HTML,
// because cutting or changing HTML can break it. Only trim without arguments
// keeps safe text safe: it can't cut into a tag.

// trim removes spaces from both ends, or the given characters: trim("-").
func trim(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("chars")
	if err != nil {
		return nil, err
	}
	text := value.ToString(input)
	if value.IsUndefined(values[0]) {
		if value.IsSafe(input) {
			return escape.SafeString(strings.TrimSpace(text)), nil
		}
		return strings.TrimSpace(text), nil
	}
	return strings.Trim(text, value.ToString(values[0])), nil
}

// replace swaps old text for new text. count limits how many are swapped.
func replace(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("old", "new", "count")
	if err != nil {
		return nil, err
	}
	if value.IsUndefined(values[0]) || value.IsUndefined(values[1]) {
		return nil, fmt.Errorf("replace needs the old and the new text")
	}
	count, err := integerArgument(values[2], "count", -1)
	if err != nil {
		return nil, err
	}
	text, old, replacement := value.ToString(input), value.ToString(values[0]), value.ToString(values[1])

	// many small swaps for a long text can give a far bigger one
	swaps := strings.Count(text, old)
	if count >= 0 {
		swaps = min(swaps, int(count))
	}
	if err := arguments.Sandbox.CheckSize(len(text) + swaps*(len(replacement)-len(old))); err != nil {
		return nil, err
	}
	return strings.Replace(text, old, replacement, int(count)), nil
}

// truncate cuts long text down to length characters, ending with "...".
//
// Like Jinja:
//   - text up to length+leeway characters long is left as it is
//   - without killwords, the cut moves back to the last space so no word is split
func truncate(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("length", "killwords", "end", "leeway")
	if err != nil {
		return nil, err
	}
	length, err := integerArgument(values[0], "length", 255)
	if err != nil {
		return nil, err
	}
	killWords := boolArgument(values[1], false)
	end := stringArgument(values[2], "...")
	leeway, err := integerArgument(values[3], "leeway", 5)
	if err != nil {
		return nil, err
	}

	text := value.ToString(input)
	characters := []rune(text)
	endLength := int64(len([]rune(end)))
	if length < endLength {
		return nil, fmt.Errorf("length must be at least the length of end (%d)", endLength)
	}
	// length+leeway could be too big for a number, so subtract instead
	extra := int64(len(characters)) - length
	if extra <= 0 || extra <= leeway {
		return text, nil
	}

	cut := string(characters[:length-endLength])
	if !killWords {
		if lastSpace := strings.LastIndex(cut, " "); lastSpace >= 0 {
			cut = cut[:lastSpace]
		}
	}
	return cut + end, nil
}

// urlencode makes a value safe to put in a URL.
// A string is escaped for use in a URL path (spaces become %20, "/" is kept).
// A map becomes a query string like a=1&b=2, with keys in sorted order.
func urlencode(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}

	if keys, values, isMap := value.MapItems(input); isMap {
		var pairs []string
		for i, key := range keys {
			pairs = append(pairs, url.QueryEscape(value.ToString(key))+"="+url.QueryEscape(value.ToString(values[i])))
		}
		return strings.Join(pairs, "&"), nil
	}

	escaped := url.QueryEscape(value.ToString(input))
	escaped = strings.ReplaceAll(escaped, "+", "%20")
	escaped = strings.ReplaceAll(escaped, "%2F", "/")
	return escaped, nil
}
