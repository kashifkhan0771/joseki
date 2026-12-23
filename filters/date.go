package filters

import (
	"fmt"
	"strings"
	"time"

	"github.com/kashifkhan0771/joseki/value"
)

// date shows a time as text: {{ post.created | date("%d %B %Y") }}.
// The format uses the same codes as Python's strftime.
//
// The input is a Go time, or text like "2026-12-23" or "2026-12-23T15:04:05Z",
// because times in JSON data are text. A missing value gives empty text.
func date(input any, arguments value.Arguments) (any, error) {
	values, err := arguments.Bind("format")
	if err != nil {
		return nil, err
	}
	when, isGiven, err := readTime(input)
	if err != nil || !isGiven {
		return "", err
	}
	return formatTime(when, stringArgument(values[0], "%Y-%m-%d"))
}

// readTime gets the time out of a value. isGiven is false for a missing value.
func readTime(input any) (when time.Time, isGiven bool, err error) {
	if when, isTime := value.Time(input); isTime {
		return when, true, nil
	}
	pointer, isPointer := input.(*time.Time)
	if input == nil || value.IsUndefined(input) || (isPointer && pointer == nil) {
		return time.Time{}, false, nil
	}
	text, isText := value.String(input)
	if !isText {
		return time.Time{}, false, fmt.Errorf("date needs a time, got %s", value.TypeName(input))
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly, time.DateTime, "2006-01-02T15:04:05"} {
		if when, err := time.Parse(layout, text); err == nil {
			return when, true, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("can't read %q as a date, write it like 2026-12-23 or 2026-12-23T15:04:05Z", text)
}

// dateCodes maps each format code to the Go layout that gives the same text.
var dateCodes = map[string]string{
	"Y": "2006", "y": "06",
	"m": "01", "-m": "1", "B": "January", "b": "Jan",
	"d": "02", "-d": "2", "e": "_2", "j": "002",
	"A": "Monday", "a": "Mon",
	"H": "15", "I": "03", "-I": "3", "p": "PM",
	"M": "04", "-M": "4", "S": "05", "-S": "5",
	"Z": "MST", "z": "-0700",
	"F": "2006-01-02", "T": "15:04:05",
}

// formatTime fills in the codes in format, like %Y.
// Each code is formatted alone: giving Go the whole text would also change
// normal text that looks like a layout, like the 2 in "part 2".
func formatTime(when time.Time, format string) (string, error) {
	var result strings.Builder
	for {
		text, rest, found := strings.Cut(format, "%")
		result.WriteString(text)
		if !found {
			return result.String(), nil
		}

		// a code is one letter, or "-" and a letter for no leading zero
		size := 1
		if strings.HasPrefix(rest, "-") {
			size = 2
		}
		if len(rest) < size {
			return "", fmt.Errorf("the date format ends with a %%, write %%%% for a percent sign")
		}
		code := rest[:size]
		format = rest[size:]

		layout, known := dateCodes[code]
		switch {
		case code == "%":
			result.WriteString("%")
		case code == "-H": // Go has no layout for this one
			fmt.Fprint(&result, when.Hour())
		case known:
			result.WriteString(when.Format(layout))
		default:
			return "", fmt.Errorf("unknown date code %q", "%"+code)
		}
	}
}
