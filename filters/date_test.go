package filters

import (
	"testing"
	"time"
)

func TestDate(t *testing.T) {
	when := time.Date(2026, 3, 5, 9, 7, 8, 0, time.FixedZone("PKT", 5*3600))
	var noTime *time.Time
	tests := []struct {
		name   string
		input  any
		format string // empty means no argument
		want   string
	}{
		{"default format", when, "", "2026-03-05"},
		{"pointer", &when, "%Y", "2026"},
		{"nil pointer", noTime, "%Y", ""},
		{"none", nil, "%Y", ""},
		{"date codes", when, "%Y %y %m %-m %B %b %d %-d %e %j", "2026 26 03 3 March Mar 05 5  5 064"},
		{"day names", when, "%A %a", "Thursday Thu"},
		{"time codes", when, "%H %-H %I %-I %p %M %-M %S %-S", "09 9 09 9 AM 07 7 08 8"},
		{"zone", when, "%Z %z", "PKT +0500"},
		{"short forms", when, "%F %T", "2026-03-05 09:07:08"},
		{"percent sign", when, "100%% %Y", "100% 2026"},
		{"text that looks like a Go layout", when, "part 2 Jan 15", "part 2 Jan 15"},
		{"date text", "2026-12-23", "%d %B", "23 December"},
		{"time text", "2026-12-23T15:04:05.5+02:00", "%H:%M %z", "15:04 +0200"},
		{"text without zone", "2026-12-23 15:04:05", "%H:%M", "15:04"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			given := arguments(nil)
			if test.format != "" {
				given = arguments(nil, test.format)
			}
			got, err := date(test.input, given)
			if err != nil || got != test.want {
				t.Errorf("got %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestDateErrors(t *testing.T) {
	when := time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		input  any
		format string
		want   string
	}{
		{"unknown code", when, "%Q", `unknown date code "%Q"`},
		{"unknown code without zero", when, "%-Y", `unknown date code "%-Y"`},
		{"ends with percent", when, "%Y %", "the date format ends with a %, write %% for a percent sign"},
		{"ends with percent and minus", when, "%-", "the date format ends with a %, write %% for a percent sign"},
		{"not a time", 5, "%Y", "date needs a time, got integer"},
		{"bad text", "soon", "%Y", `can't read "soon" as a date, write it like 2026-12-23 or 2026-12-23T15:04:05Z`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := date(test.input, arguments(nil, test.format))
			if err == nil || err.Error() != test.want {
				t.Errorf("got %v, want %s", err, test.want)
			}
		})
	}
}
