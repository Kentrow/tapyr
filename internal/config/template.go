package config

import (
	"regexp"
	"strings"
)

// placeholderRe matches the {param} placeholders of a Template. Braces
// around anything else are literal.
var placeholderRe = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Params returns the names of the params a template uses, in order.
func (t Template) Params() []string {
	matches := placeholderRe.FindAllStringSubmatch(string(t), -1)
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, m[1])
	}
	return names
}

// Expand replaces the {param} placeholders of a template by the values of
// params (see Provider.ParamValues), as they are: they are parts of a URL
// or of a header, not escaped. A "/" at the end of a value is dropped when
// the template continues with one.
func (t Template) Expand(params map[string]string) string {
	s := string(t)
	var b strings.Builder
	at := 0
	for _, m := range placeholderRe.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[at:m[0]])
		v := params[s[m[2]:m[3]]]
		at = m[1]
		if strings.HasPrefix(s[at:], "/") {
			v = strings.TrimSuffix(v, "/")
		}
		b.WriteString(v)
	}
	b.WriteString(s[at:])
	return b.String()
}

// ParamValues returns the params of an account overridden by those of a
// target, with the defaults of the provider for those neither sets, or sets
// to an empty string.
func (p *Provider) ParamValues(account, target map[string]string) map[string]string {
	out := make(map[string]string, len(account)+len(target)+len(p.Spec.Params))
	for _, m := range []map[string]string{account, target} {
		for k, v := range m {
			out[k] = v
		}
	}
	for _, s := range p.Spec.Params {
		if s.Default != "" && out[string(s.Name)] == "" {
			out[string(s.Name)] = s.Default
		}
	}
	return out
}

// PathVars returns the {name} placeholders of a request path.
func PathVars(path string) []string { return pathVars(path) }

// pathVarRe matches {name} placeholders in request paths.
var pathVarRe = regexp.MustCompile(`\{([^{}]*)\}`)

// pathVars returns the placeholders of a path template.
func pathVars(path string) []string {
	matches := pathVarRe.FindAllStringSubmatch(path, -1)
	vars := make([]string, 0, len(matches))
	for _, m := range matches {
		vars = append(vars, m[1])
	}
	return vars
}
