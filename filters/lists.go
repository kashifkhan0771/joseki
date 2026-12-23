package filters

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/kashifkhan0771/joseki/escape"
	"github.com/kashifkhan0771/joseki/value"
)

// Filters that work on lists, and on anything with a length.

func length(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	size, ok := value.Length(input)
	if !ok {
		return nil, fmt.Errorf("length needs a list, map or string, got %s", value.TypeName(input))
	}
	return int64(size), nil
}

func list(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	return listOf(input, "list")
}

func first(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	items, err := listOf(input, "first")
	if err != nil || len(items) == 0 {
		return value.Undefined{}, err
	}
	return items[0], nil
}

func last(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	items, err := listOf(input, "last")
	if err != nil || len(items) == 0 {
		return value.Undefined{}, err
	}
	return items[len(items)-1], nil
}

// join puts the items together as text, with a separator between them.
// With attribute, it joins that attribute of each item: join(", ", attribute="name").
// If an item or the separator is safe HTML, the others are escaped and the result is safe.
func join(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("separator", "attribute")
	if err != nil {
		return nil, err
	}
	items, err := listOf(input, "join")
	if err != nil {
		return nil, err
	}

	anySafe := value.IsSafe(values[0])
	for i, item := range items {
		if !value.IsUndefined(values[1]) {
			item, err = value.Attribute(item, value.ToString(values[1]), arguments.Sandbox)
			if err != nil {
				return nil, err
			}
			items[i] = item
		}
		anySafe = anySafe || value.IsSafe(item)
	}

	show := value.ToString
	if anySafe {
		show = func(item any) string { return string(value.Escape(item)) }
	}
	separator := show(values[0])
	parts := make([]string, len(items))
	size := len(separator) * max(len(items)-1, 0)
	for i, item := range items {
		parts[i] = show(item)
		size += len(parts[i])
	}
	// a long separator between many items can be far bigger than both
	if err := arguments.Sandbox.CheckSize(size); err != nil {
		return nil, err
	}
	text := strings.Join(parts, separator)
	if anySafe {
		return escape.SafeString(text), nil
	}
	return text, nil
}

// reverse turns a string or list around.
func reverse(input any, arguments value.Arguments) (any, error) {
	if _, err := arguments.Bind(); err != nil {
		return nil, err
	}
	if text, isString := value.String(input); isString {
		characters := []rune(text)
		slices.Reverse(characters)
		return string(characters), nil
	}
	items, err := listOf(input, "reverse")
	if err != nil {
		return nil, err
	}
	slices.Reverse(items)
	return items, nil
}

// sortFilter sorts a list. Like Jinja, text is sorted without caring about
// upper and lower case, unless case_sensitive is true.
// With attribute, items are sorted by that attribute: sort(attribute="age").
func sortFilter(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("reverse", "case_sensitive", "attribute")
	if err != nil {
		return nil, err
	}
	reversed := boolArgument(values[0], false)
	caseSensitive := boolArgument(values[1], false)
	items, err := listOf(input, "sort")
	if err != nil {
		return nil, err
	}

	// work out the value to sort each item by
	type sortEntry struct {
		key  any
		item any
	}
	entries := make([]sortEntry, len(items))
	for i, item := range items {
		key := item
		if !value.IsUndefined(values[2]) {
			key, err = value.Attribute(item, value.ToString(values[2]), arguments.Sandbox)
			if err != nil {
				return nil, err
			}
		}
		if text, isString := value.String(key); isString && !caseSensitive {
			key = strings.ToLower(text)
		}
		entries[i] = sortEntry{key: key, item: item}
	}

	// sort, keeping the first error if two items can't be compared
	var compareError error
	sort.SliceStable(entries, func(i, j int) bool {
		order, err := value.Compare(entries[i].key, entries[j].key)
		if err != nil && compareError == nil {
			compareError = err
		}
		if reversed {
			return order > 0
		}
		return order < 0
	})
	if compareError != nil {
		return nil, compareError
	}

	sorted := make([]any, len(entries))
	for i, entry := range entries {
		sorted[i] = entry.item
	}
	return sorted, nil
}

// listOf gets the items of a value, or explains which filter needed a list.
func listOf(input any, filterName string) ([]any, error) {
	items, ok := value.List(input)
	if !ok {
		return nil, fmt.Errorf("%s needs a list, map or string, got %s", filterName, value.TypeName(input))
	}
	return items, nil
}
