package value

import "reflect"

// These functions answer the same questions as Attribute and List, but for a
// Go type instead of a value. The static checker uses them.
// A nil type means "not known", like the values in a map[string]any.

// AttributeType tells what object.name gives when object has type t.
// It must look in the same places, in the same order, as Attribute.
//
// found is false when no value of this type can have the name.
// isMethod is true when the name is a method.
func AttributeType(t reflect.Type, name string) (result reflect.Type, found, isMethod bool) {
	inner := InnerType(t)
	if inner == nil {
		return nil, true, false
	}

	fields := &structFields{}
	switch inner.Kind() {
	case reflect.Map:
		return KnownType(inner.Elem()), true, false
	case reflect.Struct:
		fields = fieldsOf(inner)
	}

	if field, found := fields.byTag[name]; found {
		return KnownType(field.Type), true, false
	}
	for _, candidate := range nameCandidates(name) {
		if field, found := fields.byName[candidate]; found {
			return KnownType(field.Type), true, false
		}
		if method, found := methodOfType(t, candidate); found {
			// the first input is the value the method belongs to
			if method.Type.NumIn() == 1 {
				return resultType(method.Type), true, true
			}
			return nil, true, true
		}
	}
	return nil, false, false
}

// MethodResult tells what object.name(...) gives when name is a method of t.
func MethodResult(t reflect.Type, name string) (result reflect.Type, found bool) {
	if t == nil {
		return nil, false
	}
	for _, candidate := range nameCandidates(name) {
		if method, found := methodOfType(t, candidate); found {
			return resultType(method.Type), true
		}
	}
	return nil, false
}

// CallResult tells what calling a function of type t gives.
func CallResult(t reflect.Type) reflect.Type {
	if t == nil || t.Kind() != reflect.Func {
		return nil
	}
	return resultType(t)
}

// ItemTypes tells what looping over a value of type t gives:
// the keys and values of a map, or the items of a list or string as key.
// ok is false when values of this type can't be looped over.
func ItemTypes(t reflect.Type) (key, item reflect.Type, ok bool) {
	inner := InnerType(t)
	if inner == nil {
		return nil, nil, true
	}
	switch inner.Kind() {
	case reflect.Map:
		return KnownType(inner.Key()), KnownType(inner.Elem()), true
	case reflect.Slice, reflect.Array:
		return KnownType(inner.Elem()), nil, true
	case reflect.String:
		return reflect.TypeFor[string](), nil, true
	}
	return nil, nil, false
}

// InnerType follows pointers to the type inside, the same as unwrap does for values.
func InnerType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return KnownType(t)
}

// KnownType gives nil for an interface type, because the value inside can be anything.
func KnownType(t reflect.Type) reflect.Type {
	if t == nil || t.Kind() == reflect.Interface {
		return nil
	}
	return t
}

// methodOfType is findMethod for a type.
func methodOfType(t reflect.Type, name string) (reflect.Method, bool) {
	if method, found := t.MethodByName(name); found {
		return method, true
	}
	if t.Kind() != reflect.Pointer {
		return reflect.PointerTo(t).MethodByName(name)
	}
	return reflect.Method{}, false
}

// resultType is the type of the first thing a function returns.
func resultType(function reflect.Type) reflect.Type {
	if function.NumOut() == 0 {
		return nil
	}
	return KnownType(function.Out(0))
}
