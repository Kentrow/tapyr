package guaranteed

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestCompare(t *testing.T) {
	_, frozen, err := parse(`# A list.

a: integer label=x
b: string
c
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, current string
		gone, added   []string
		merged        string
	}{
		{
			name: "unchanged", current: "a: integer label=x\nb: string\nc",
			merged: "a: integer label=x\nb: string\nc\n",
		},
		{
			name: "a name and an attribute more", current: "a: integer label=x label=y\nb: string\nc\nd: number",
			added:  []string{"a: + label=y", "d: number"},
			merged: "a: integer label=x label=y\nb: string\nc\nd: number\n",
		},
		{
			name: "a name less", current: "a: integer label=x\nc",
			gone:   []string{"b is gone"},
			merged: "a: integer label=x\nb: string\nc\n",
		},
		{
			name: "renamed", current: "a: integer label=x\nb2: string\nc",
			gone: []string{"b is gone"}, added: []string{"b2: string"},
			merged: "a: integer label=x\nb: string\nb2: string\nc\n",
		},
		{
			name: "another type", current: "a: label=x number\nb: string\nc",
			gone: []string{`a lost "integer", and is now "label=x number"`}, added: []string{"a: + number"},
			merged: "a: integer label=x\nb: string\nc\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, current, err := parse(tt.current)
			if err != nil {
				t.Fatal(err)
			}
			gone, added := compare(frozen, current)
			if d := cmp.Diff(tt.gone, gone); d != "" {
				t.Errorf("gone (-want +got):\n%s", d)
			}
			if d := cmp.Diff(tt.added, added); d != "" {
				t.Errorf("added (-want +got):\n%s", d)
			}
			if d := cmp.Diff(tt.merged, render(merge(frozen, current))); d != "" {
				t.Errorf("updated list (-want +got):\n%s", d)
			}
		})
	}
}

func TestParse(t *testing.T) {
	header, names, err := parse("# One.\n# Two.\n\nGET /a 200 .items[].id: always string\n")
	if err != nil {
		t.Fatal(err)
	}
	if header != "# One.\n# Two.\n\n" {
		t.Errorf("header %q", header)
	}
	if d := cmp.Diff(Names{"GET /a 200 .items[].id": {"always", "string"}}, names); d != "" {
		t.Errorf("names (-want +got):\n%s", d)
	}
	if _, _, err := parse("a\na: string\n"); err == nil || !strings.Contains(err.Error(), "listed twice") {
		t.Errorf("a name listed twice: %v", err)
	}
}

func TestAddSchema(t *testing.T) {
	var root map[string]any
	if err := json.Unmarshal([]byte(`{
		"$defs": {
			"Level": {"type": "string", "enum": ["low", "high"]},
			"Node": {"type": "object", "properties": {"child": {"$ref": "#/$defs/Node"}}},
			"Page": {"type": "object", "required": ["items"], "properties": {"items": {"type": "array"}}}
		},
		"type": "object",
		"required": ["level"],
		"properties": {
			"level": {"$ref": "#/$defs/Level", "default": "low"},
			"labels": {"type": "object", "additionalProperties": {"type": "string"}},
			"node": {"$ref": "#/$defs/Node"},
			"page": {"$ref": "#/$defs/Page", "properties": {"items": {"items": {"type": "integer"}}}}
		},
		"allOf": [
			{"properties": {"extra": {"type": "boolean"}}},
			{"if": {}, "then": {"properties": {"ignored": {"type": "string"}}}}
		]
	}`), &root); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[Direction]string{
		Input: `doc: object
doc.extra: boolean optional
doc.labels: object optional
doc.labels.*: string
doc.level: default=low string value=high value=low
doc.node: object optional
doc.node.child: optional
doc.page: object optional
doc.page.items: array
doc.page.items[]: integer
`,
		Output: `doc: object
doc.extra: boolean
doc.labels: object
doc.labels.*: string
doc.level: always default=low string value=high value=low
doc.node: object
doc.node.child
doc.page: object
doc.page.items: always array
doc.page.items[]: integer
`,
	} {
		n := Names{}
		if err := n.AddSchema("doc", root, root, dir); err != nil {
			t.Fatal(err)
		}
		if d := cmp.Diff(want, render(n)); d != "" {
			t.Errorf("direction %d (-want +got):\n%s", dir, d)
		}
	}
	if err := (Names{}).AddSchema("doc", root, map[string]any{"$ref": "#/$defs/Nope"}, Input); err == nil {
		t.Error("an unknown reference is accepted")
	}
}
