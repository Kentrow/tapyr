package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml/token"
)

// deprecatedAPIVersion is the previous version of the format (ADR 0019).
// Its documents are validated against their own schemas, frozen in
// schemas/v1alpha1, then converted in memory. The same conversion drives
// tapyr migrate, which applies its edits to the text of the file.
const deprecatedAPIVersion = "tapyr/v1alpha1"

// renamedTypes are the types of v1alpha1 that were not spelled like the
// block they open.
var renamedTypes = map[string]string{
	"remote_write":              string(OutputRemoteWrite),
	"link_header":               string(PaginationLinkHeader),
	"session_login":             string(AuthSessionLogin),
	"oauth2_client_credentials": string(AuthOAuth2ClientCredentials),
	"oauth2_authorization_code": string(AuthOAuth2AuthorizationCode),
}

// editKind is what an edit does to the text of a document.
type editKind int

const (
	editKey    editKind = iota // rename a key
	editValue                  // replace a scalar
	editRemove                 // remove a key and its value
	editInsert                 // add a key after another one
)

// edit is a change of the text of a document, located by the positions of
// the parsed document.
type edit struct {
	kind editKind
	// key and value are the positions of the entry in the file; key is nil
	// when the entry has no text of its own (it comes from a merge key).
	key   *token.Position
	value token.Position
	// old is the key, or the text of the value without its quotes; new is
	// what replaces it, or the text of the entry to insert.
	old, new string
}

// conversion converts a v1alpha1 document: it changes the tree, and records
// the matching edits of the text.
type conversion struct {
	tree  map[string]any
	idx   *positionIndex
	edits []edit
	diags Diagnostics
	// renames maps the pointer of a key, before the conversion, to its new
	// name.
	renames map[string]string
}

// convertDocument converts the tree of a valid v1alpha1 document to
// v1beta1, in place, and returns the edits that do the same to its text.
// What has no equivalent is an error. Positions stay those of the text.
func convertDocument(kind Kind, tree map[string]any, idx *positionIndex) ([]edit, Diagnostics) {
	c := &conversion{tree: tree, idx: idx, renames: map[string]string{}}
	c.setValue(nil, "apiVersion", APIVersion)
	spec := []string{"spec"}
	switch kind {
	case KindProvider:
		c.renameType(child(spec, "auth"), "type")
		c.pagination(child(spec, "pagination"))
		for i := range c.list(child(spec, "limits")) {
			limit := []string{"spec", "limits", strconv.Itoa(i)}
			c.renameKey(limit, "kind", "type")
			c.renameKey(child(limit, "source"), "kind", "type")
		}
		c.templates()
	case KindJobTemplate, KindJob:
		c.pagination(child(spec, "pagination"))
		c.definition()
	case KindOutput:
		c.renameType(spec, "type")
	case KindAccount:
		c.convertValue(child(spec, "budget"), "share", percentText)
	case KindSettings:
		debug := []string{"spec", "server", "debug"}
		c.convertValue(debug, "maxBodyBytes", sizeText)
		c.renameKey(debug, "maxBodyBytes", "maxBodySize")
	case KindSimulation:
		for i := range c.list(child(spec, "routes")) {
			c.renameType([]string{"spec", "routes", strconv.Itoa(i)}, "pagination")
		}
	case KindScenario:
		for i := range c.list(child(spec, "steps")) {
			step := []string{"spec", "steps", strconv.Itoa(i)}
			c.convertValue(child(step, "errors"), "ratio", percentText)
			c.convertValue(child(step, "externalConsumption"), "ratePerHour", func(n json.Number) string { return decimal(n) + "/h" })
			c.renameKey(child(step, "externalConsumption"), "ratePerHour", "rate")
		}
	}
	idx.rename(c.renames)
	return c.edits, c.diags
}

func (c *conversion) errorf(tokens []string, format string, args ...any) {
	c.diags = append(c.diags, Diagnostic{
		Pos: c.idx.position(tokens, false), Path: c.idx.path(tokens), Message: fmt.Sprintf(format, args...),
	})
}

// value returns the value at tokens, or nil.
func (c *conversion) value(tokens []string) any {
	var v any = c.tree
	for _, t := range tokens {
		switch n := v.(type) {
		case map[string]any:
			v = n[t]
		case []any:
			i, err := strconv.Atoi(t)
			if err != nil || i < 0 || i >= len(n) {
				return nil
			}
			v = n[i]
		default:
			return nil
		}
	}
	return v
}

func (c *conversion) object(tokens []string) map[string]any {
	m, _ := c.value(tokens).(map[string]any)
	return m
}

func (c *conversion) list(tokens []string) []any {
	l, _ := c.value(tokens).([]any)
	return l
}

// record adds an edit of the entry at tokens.
func (c *conversion) record(kind editKind, tokens []string, old, replacement string) {
	e := edit{kind: kind, old: old, new: replacement}
	if n, exact := c.idx.lookup(tokens); exact {
		e.key, e.value = n.key, n.value
	}
	c.edits = append(c.edits, e)
}

func (c *conversion) renameKey(parent []string, key, name string) {
	m := c.object(parent)
	v, ok := m[key]
	if !ok {
		return
	}
	delete(m, key)
	m[name] = v
	c.renames[pointer(child(parent, key))] = name
	c.record(editKey, child(parent, key), key, name)
}

func (c *conversion) setValue(parent []string, key, value string) {
	m := c.object(parent)
	old, ok := m[key]
	if !ok || old == value {
		return
	}
	m[key] = value
	raw, _ := c.idx.raw(child(parent, key))
	c.record(editValue, child(parent, key), raw, value)
}

// renameType gives a type the name of the block it opens.
func (c *conversion) renameType(parent []string, key string) {
	if old, ok := c.object(parent)[key].(string); ok && renamedTypes[old] != "" {
		c.setValue(parent, key, renamedTypes[old])
	}
}

// convertValue replaces a number by its text with a unit.
func (c *conversion) convertValue(parent []string, key string, text func(json.Number) string) {
	if n, ok := c.object(parent)[key].(json.Number); ok {
		c.setValue(parent, key, text(n))
	}
}

func (c *conversion) remove(parent []string, key string) {
	delete(c.object(parent), key)
	c.record(editRemove, child(parent, key), key, "")
}

func (c *conversion) pagination(at []string) {
	c.renameType(at, "type")
	c.renameKey(child(at, "offset"), "limitParam", "pageSizeParam")
	c.renameKey(child(at, "page"), "sizeParam", "pageSizeParam")
}

// definition converts the fields shared by JobTemplate and Job.
func (c *conversion) definition() {
	spec := []string{"spec"}
	extract := c.object(child(spec, "extract"))
	if role, ok := c.object(spec)["role"].(string); ok {
		at := child(spec, "role")
		metrics := 0
		for _, field := range []string{"metrics", "info", "post"} {
			l, _ := extract[field].([]any)
			metrics += len(l)
		}
		switch {
		case role != "metrics" && extract["inventory"] == nil:
			c.errorf(at, "role %s requires extract.inventory", role)
		case role == "inventory" && metrics > 0:
			c.errorf(at, "role: inventory ignores the metrics this job declares, and %s has no role: write role: both to send them, or remove them", APIVersion)
		}
		c.remove(spec, "role")
	}
	for _, field := range []string{"metrics", "post"} {
		metrics := []string{"spec", "extract", field}
		for i := range c.list(metrics) {
			c.renameKey(child(metrics, strconv.Itoa(i)), "windowField", "window")
		}
	}
	c.renameKey(child(spec, "extract"), "post", "runMetrics")
	if outputs, ok := c.object(spec)["outputs"].([]any); ok && len(outputs) == 0 {
		c.remove(spec, "outputs")
	}
}

// templates converts the Go templates of a provider to {param} placeholders,
// and their defaults to defaults of the params.
func (c *conversion) templates() {
	fields := [][]string{{"spec", "baseURL"}}
	for _, h := range sortedKeys(c.object([]string{"spec", "defaults", "headers"})) {
		fields = append(fields, []string{"spec", "defaults", "headers", h})
	}
	for _, f := range []string{"tokenURL"} {
		fields = append(fields, []string{"spec", "auth", "oauth2ClientCredentials", f})
	}
	for _, f := range []string{"authorizeURL", "tokenURL", "deviceAuthorizationURL", "redirectURL"} {
		fields = append(fields, []string{"spec", "auth", "oauth2AuthorizationCode", f})
	}

	defaults := map[string]string{}
	params := c.list([]string{"spec", "params"})
	param := func(name string) int {
		return slices.IndexFunc(params, func(p any) bool {
			m, _ := p.(map[string]any)
			return m["name"] == name
		})
	}
	for _, at := range fields {
		text, ok := c.value(at).(string)
		if !ok {
			continue
		}
		out, uses, err := convertTemplate(text, len(at) == 2)
		if err != nil {
			c.errorf(at, "%v: %s has {param} placeholders and a default on the param instead of Go templates", err, APIVersion)
			continue
		}
		for _, u := range uses {
			i := param(u.param)
			if i < 0 {
				c.errorf(at, "param %s is not declared in params: declare it, %s requires it", u.param, APIVersion)
				continue
			}
			required, _ := params[i].(map[string]any)["required"].(bool)
			prev, seen := defaults[u.param]
			switch {
			case required:
				// Every account sets it: a default was never used.
			case seen && prev != u.def:
				c.errorf(at, "param %s has two defaults, %q and %q: %s has one per param", u.param, prev, u.def, APIVersion)
			case u.def == "":
				c.errorf(at, "param %s may have no value: make it required, or give it a default here", u.param)
			default:
				defaults[u.param] = u.def
			}
		}
		c.setValue(at[:len(at)-1], at[len(at)-1], out)
	}
	for _, name := range sortedKeys(defaults) {
		i := param(name)
		params[i].(map[string]any)["default"] = defaults[name]
		c.record(editInsert, []string{"spec", "params", strconv.Itoa(i), "name"}, name, defaults[name])
	}
}

// templateUse is a param used by a Go template, with its default.
type templateUse struct{ param, def string }

var (
	// goTemplateRe matches the templates with an equivalent: a param, then
	// default and trimSuffix "/", in any order.
	goTemplateRe = regexp.MustCompile(`\{\{\s*\.params\.([A-Za-z_][A-Za-z0-9_]*)((?:\s*\|\s*(?:default\s+"[^"\\]*"|trimSuffix\s+"/"))*)\s*\}\}`)
	defaultRe    = regexp.MustCompile(`default\s+"([^"\\]*)"`)
)

// convertTemplate converts a Go template to a string with {param}
// placeholders. baseURL is true for the base URL, whose last "/" is always
// dropped.
func convertTemplate(text string, baseURL bool) (string, []templateUse, error) {
	var out strings.Builder
	var uses []templateUse
	at := 0
	literal := func(s string) error {
		if strings.Contains(s, "{{") || strings.Contains(s, "}}") {
			return errors.New("this Go template has no equivalent")
		}
		if m := placeholderRe.FindString(s); m != "" {
			return fmt.Errorf("%s was plain text and would now be a param", m)
		}
		out.WriteString(s)
		return nil
	}
	for _, m := range goTemplateRe.FindAllStringSubmatchIndex(text, -1) {
		if err := literal(text[at:m[0]]); err != nil {
			return "", nil, err
		}
		at = m[1]
		u, pipe := templateUse{param: text[m[2]:m[3]]}, text[m[4]:m[5]]
		if d := defaultRe.FindAllStringSubmatch(pipe, -1); len(d) > 1 {
			return "", nil, errors.New("this Go template has no equivalent")
		} else if len(d) == 1 {
			u.def = d[0][1]
		}
		if strings.Contains(pipe, "trimSuffix") {
			// Placeholders drop the last "/" of a value before another one,
			// and the base URL its own.
			if !strings.HasPrefix(text[at:], "/") && (at != len(text) || !baseURL) {
				return "", nil, errors.New(`trimSuffix "/" has no equivalent here`)
			}
			u.def = strings.TrimSuffix(u.def, "/")
		}
		uses = append(uses, u)
		out.WriteString("{" + u.param + "}")
	}
	if err := literal(text[at:]); err != nil {
		return "", nil, err
	}
	return out.String(), uses, nil
}

// decimal is a number without an exponent.
func decimal(n json.Number) string {
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// percentText converts a ratio to a percentage. It moves the decimal point
// of the text: 0.07*100 is not 7 in floating point.
func percentText(n json.Number) string {
	units, frac, _ := strings.Cut(decimal(n), ".")
	frac += "00"
	units = strings.TrimLeft(units+frac[:2], "0")
	if units == "" {
		units = "0"
	}
	if frac = strings.TrimRight(frac[2:], "0"); frac != "" {
		units += "." + frac
	}
	return units + "%"
}

// sizeText converts a number of bytes to a size with the largest unit that
// divides it.
func sizeText(n json.Number) string {
	b, err := n.Int64()
	if err != nil {
		return decimal(n) + "B"
	}
	return Size(b).String()
}
