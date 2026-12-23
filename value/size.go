package value

import (
	"fmt"
	"reflect"

	"github.com/kashifkhan0771/joseki/escape"
)

// maxSizeDepth is how deep TextSize looks. A deeper value counts as too big,
// because showing it as text would use a lot of stack.
const maxSizeDepth = 1000

// TextSize works out how many bytes a value takes as text, or a bit more, without
// making that text. It stops when it is over limit, and then returns a
// number bigger than limit.
//
// A small template can build a huge value: after {% set l = [l, l] %} thirty
// times, l takes little memory, but printing it would take gigabytes.
func TextSize(v any, limit int) int {
	s := &sizer{limit: limit}
	s.add(v, 0)
	return s.size
}

type sizer struct {
	size  int
	limit int
}

// add counts one value, and the lists and maps inside it. The extra bytes are
// for what fmt writes around them, like the brackets in [a b] and map[a:b].
func (s *sizer) add(v any, depth int) {
	s.size++
	if s.size > s.limit {
		return
	}
	if depth > maxSizeDepth {
		s.size = s.limit + 1
		return
	}

	switch v := v.(type) {
	case nil:
		s.size += len("<nil>")
	case Undefined:
		s.size += len(v.Name) + 2
	case string:
		s.size += len(v)
	case escape.SafeString:
		s.size += len(v)
	case []any:
		s.size += 2
		for _, item := range v {
			if s.size > s.limit {
				return
			}
			s.add(item, depth+1)
		}
	case map[string]any:
		s.size += len("map[]")
		for key, item := range v {
			if s.size > s.limit {
				return
			}
			s.size += len(key) + 1
			s.add(item, depth+1)
		}
	default:
		s.addGo(reflect.ValueOf(v), depth, true)
	}
}

// addGo counts a value of any Go type, the way fmt shows it:
// a pointer is followed at the top, and is only an address deeper inside.
func (s *sizer) addGo(v reflect.Value, depth int, top bool) {
	s.size++
	if s.size > s.limit {
		return
	}
	if depth > maxSizeDepth {
		s.size = s.limit + 1
		return
	}
	if !v.IsValid() {
		s.size += len("<nil>")
		return
	}
	if v.CanInterface() {
		switch shown := v.Interface().(type) {
		case fmt.Stringer, error:
			s.size += len(fmt.Sprint(shown))
			return
		}
	}

	switch v.Kind() {
	case reflect.String:
		s.size += v.Len()
	case reflect.Interface:
		s.addGo(v.Elem(), depth+1, top)
	case reflect.Pointer:
		if top {
			s.addGo(v.Elem(), depth+1, false)
		} else {
			s.size += 16
		}
	case reflect.Slice, reflect.Array:
		s.size += 2
		for i := 0; i < v.Len() && s.size <= s.limit; i++ {
			s.addGo(v.Index(i), depth+1, false)
		}
	case reflect.Struct:
		s.size += len("&{}")
		for i := 0; i < v.NumField() && s.size <= s.limit; i++ {
			s.addGo(v.Field(i), depth+1, false)
		}
	case reflect.Map:
		s.size += len("&map[]")
		for items := v.MapRange(); items.Next() && s.size <= s.limit; {
			s.addGo(items.Key(), depth+1, false)
			s.addGo(items.Value(), depth+1, false)
		}
	default:
		s.size += 24 // a number, bool or function: this is the longest float
	}
}
