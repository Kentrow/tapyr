package api

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/kentrow/tapyr/internal/guaranteed"
)

// uiRoutes are the routes made for the web UI, which any version may change.
var uiRoutes = []string{"/api/v1/graph", "/api/v1/events", "/api/v1/debug/"}

// TestGuaranteedNames keeps the routes of the status API, their parameters
// and the fields of their responses, from the OpenAPI description (the
// other tests check every response against it).
func TestGuaranteedNames(t *testing.T) {
	var doc map[string]any
	if err := yaml.Unmarshal(OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	components := object(doc["components"])
	deref := func(v any, kind string) map[string]any {
		m := object(v)
		if ref, ok := m["$ref"].(string); ok {
			name := strings.TrimPrefix(ref, "#/components/"+kind+"/")
			if m = object(object(components[kind])[name]); m == nil {
				t.Fatalf("unknown reference %s", ref)
			}
		}
		return m
	}
	names := guaranteed.Names{}
	paths := object(doc["paths"])
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		if slices.ContainsFunc(uiRoutes, func(r string) bool { return strings.HasPrefix(path, r) }) {
			continue
		}
		for method, v := range object(paths[path]) {
			op, route := object(v), strings.ToUpper(method)+" "+path
			names.Add(route)
			params, _ := op["parameters"].([]any)
			for _, v := range params {
				p := deref(v, "parameters")
				name := route + " " + p["in"].(string) + " " + p["name"].(string)
				if p["required"] != true {
					names.Add(name, "optional")
				}
				if err := names.AddSchema(name, doc, object(p["schema"]), guaranteed.Input); err != nil {
					t.Fatal(err)
				}
			}
			for status, v := range object(op["responses"]) {
				for media, v := range object(deref(v, "responses")["content"]) {
					name := route + " " + status + " "
					names.Add(route+" "+status, media)
					if media != "application/json" {
						continue
					}
					if err := names.AddSchema(name, doc, object(object(v)["schema"]), guaranteed.Output); err != nil {
						t.Fatal(err)
					}
					delete(names, name)
				}
			}
		}
	}
	guaranteed.Check(t, "status-api.txt", names)
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
