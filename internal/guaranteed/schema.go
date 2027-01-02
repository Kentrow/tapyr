package guaranteed

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Direction says who writes the documents a schema describes, which decides
// what may change about a field.
type Direction int

const (
	// Input is written by users: a field they may omit stays optional.
	Input Direction = iota
	// Output is written by Tapyr: a field always there stays there.
	Output
)

// AddSchema adds the fields of a JSON Schema, as prefix.field, with their
// types, accepted values and defaults. root resolves the references
// ("#/...") of the schema. Lists are written field[], maps field.*.
func (n Names) AddSchema(prefix string, root, schema map[string]any, dir Direction) error {
	w := &schemaWalker{names: n, root: root, dir: dir, required: map[string]bool{}}
	if err := w.walk(prefix, schema, nil); err != nil {
		return err
	}
	// A field is required as soon as one part of the schema requires it.
	for field := range w.required {
		n[field] = slices.DeleteFunc(n[field], func(a string) bool { return a == "optional" })
	}
	return nil
}

type schemaWalker struct {
	names    Names
	root     map[string]any
	dir      Direction
	required map[string]bool
}

// walk adds the attributes of a schema to the name at, and its fields
// below. refs are the references followed to get there, to stop at a
// schema that contains itself.
func (w *schemaWalker) walk(at string, s map[string]any, refs []string) error {
	if ref, ok := s["$ref"].(string); ok && !slices.Contains(refs, ref) {
		target, err := w.resolve(ref)
		if err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if err := w.walk(at, target, append(slices.Clone(refs), ref)); err != nil {
			return err
		}
	}
	w.names.Add(at, attributes(s)...)
	for _, part := range list(s["allOf"]) {
		// The conditions (if, then) only refuse some combinations.
		if p, ok := part.(map[string]any); ok && p["if"] == nil {
			if err := w.walk(at, p, refs); err != nil {
				return err
			}
		}
	}
	required := list(s["required"])
	props, _ := s["properties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		field := at + "." + name
		p, _ := props[name].(map[string]any)
		switch req := slices.Contains(required, any(name)); {
		case req && w.dir == Output:
			w.names.Add(field, "always")
		case req:
			w.required[field] = true
		case w.dir == Input:
			w.names.Add(field, "optional")
		}
		if err := w.walk(field, p, refs); err != nil {
			return err
		}
	}
	for suffix, key := range map[string]string{"[]": "items", ".*": "additionalProperties"} {
		if sub, ok := s[key].(map[string]any); ok {
			if err := w.walk(at+suffix, sub, refs); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *schemaWalker) resolve(ref string) (map[string]any, error) {
	var at any = w.root
	for part := range strings.SplitSeq(strings.TrimPrefix(ref, "#/"), "/") {
		m, _ := at.(map[string]any)
		at = m[part]
	}
	m, ok := at.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unknown reference %s", ref)
	}
	return m, nil
}

// attributes returns the types, accepted values and default of a schema.
func attributes(s map[string]any) []string {
	var out []string
	switch t := s["type"].(type) {
	case string:
		out = append(out, t)
	case []any:
		for _, v := range t {
			out = append(out, fmt.Sprint(v))
		}
	}
	for _, v := range list(s["enum"]) {
		out = append(out, "value="+text(v))
	}
	if d, ok := s["default"]; ok {
		out = append(out, "default="+text(d))
	}
	return out
}

// text writes a value as in YAML: strings without quotes.
func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}
