package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// ignoreSource compares documents without the place they were read from.
var ignoreSource = cmpopts.IgnoreTypes(&Source{})

func migrate(t *testing.T, l *Loader, file string, data string) *Migration {
	t.Helper()
	m, err := l.Migrate(file, []byte(data))
	if err != nil {
		t.Fatalf("Migrate(%s): %v", file, err)
	}
	return m
}

// TestMigrateLayout converts a file with the layouts people write: flow
// mappings, quotes, comments, anchors. The golden file is the result.
func TestMigrateLayout(t *testing.T) {
	l := newTestLoader(t)
	file := filepath.Join("testdata", "migrate", "layout.yaml")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	m := migrate(t, l, file, string(data))
	golden := filepath.Join("testdata", "migrate", "layout.golden")
	if *update {
		if err := os.WriteFile(golden, m.Data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(m.Data)); diff != "" {
		t.Errorf("converted text (-want +got):\n%s", diff)
	}
	if len(m.Warnings) != 1 || m.Warnings[0].Pos.Line != 35 {
		t.Errorf("warnings = %v, want the document commented out at line 35", m.Warnings)
	}
	if again := migrate(t, l, file, string(m.Data)); again.Changed() || string(again.Data) != string(m.Data) {
		t.Errorf("a second run changes the file:\n%s", again.Diff())
	}
}

// TestMigrateFrozenPackages converts the built-in packages and the examples
// as they were in tapyr/v1alpha1 (testdata/v1alpha1, never edited): read as
// they are or after tapyr migrate, they give the same documents, and no
// comment is lost.
func TestMigrateFrozenPackages(t *testing.T) {
	l := newTestLoader(t)
	everyKind := map[Kind]bool{}
	for _, k := range allKinds {
		everyKind[k] = true
	}
	files, diags := ListFiles([]string{filepath.Join("testdata", "v1alpha1")})
	if len(diags) > 0 || len(files) < 100 {
		t.Fatalf("%d files, %v", len(files), diags)
	}
	comment := regexp.MustCompile(`(^|\s)#.*`)
	comments := func(text string) []string {
		var out []string
		for line := range strings.Lines(text) {
			if c := strings.TrimSpace(comment.FindString(line)); c != "" {
				out = append(out, c)
			}
		}
		return out
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := migrate(t, l, file, string(data))
		before, deprecated, diags := l.parseDocuments(file, data, everyKind)
		if len(diags) > 0 || !deprecated {
			t.Fatalf("%s: deprecated %v, %v", file, deprecated, diags)
		}
		after, deprecated, diags := l.parseDocuments(file, m.Data, everyKind)
		if len(diags) > 0 || deprecated {
			t.Fatalf("%s converted: deprecated %v, %v", file, deprecated, diags)
		}
		if diff := cmp.Diff(before, after, ignoreSource); diff != "" {
			t.Errorf("%s: read as it is and converted (-as it is +converted):\n%s", file, diff)
		}
		if diff := cmp.Diff(comments(string(data)), comments(string(m.Data))); diff != "" {
			t.Errorf("%s: comments (-before +after):\n%s", file, diff)
		}
	}
}

// TestDeprecatedPackageWarning checks that a package in the previous version
// is reported once, not once per file.
func TestDeprecatedPackageWarning(t *testing.T) {
	l := newTestLoader(t)
	pkg, err := l.LoadPackage(os.DirFS("testdata/v1alpha1/providers/example-sim"), "example-sim", "example-sim", "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkg.Warnings) != 1 || !strings.Contains(pkg.Warnings[0].Message, "tapyr migrate --write example-sim") {
		t.Errorf("warnings of the package = %v, want one with the command", pkg.Warnings)
	}
}

// TestDeprecatedFileWarning mixes both versions in one configuration: one
// warning per file, even with several documents.
func TestDeprecatedFileWarning(t *testing.T) {
	l := newTestLoader(t)
	dir := t.TempDir()
	account := func(version, name string) string {
		return "apiVersion: tapyr/" + version + "\nkind: Account\nmetadata: { name: " + name + " }\nspec: { provider: x }\n"
	}
	for name, text := range map[string]string{
		"old.yaml": account("v1alpha1", "a") + "---\n" + account("v1alpha1", "b"),
		"new.yaml": account("v1beta1", "c"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := l.Parse([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "old.yaml")
	want := old + ": uses tapyr/v1alpha1, which Tapyr 1.0 will no longer read: convert it to tapyr/v1beta1 with tapyr migrate --write " + old
	if len(cfg.Accounts) != 3 || len(cfg.Warnings) != 1 || cfg.Warnings[0].String() != want {
		t.Errorf("%d accounts, warnings = %v\nwant %s", len(cfg.Accounts), cfg.Warnings, want)
	}
}

func TestMigrateText(t *testing.T) {
	const head = "apiVersion: tapyr/v1alpha1\nkind: Account\nmetadata: { name: a }\n"
	const newHead = "apiVersion: tapyr/v1beta1\nkind: Account\nmetadata: { name: a }\n"
	tests := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"another program", "services: { web: { image: x } }\n", "services: { web: { image: x } }\n"},
		{"broken, of another program", "a: [\n", "a: [\n"},
		{"no final newline", head + "spec: { provider: x, budget: { share: 1 } }", newHead + "spec: { provider: x, budget: { share: 100% } }"},
		{
			"carriage returns",
			strings.ReplaceAll(head+"spec:\n  provider: x # p\n  budget:\n    share: 0.5\n", "\n", "\r\n"),
			strings.ReplaceAll(newHead+"spec:\n  provider: x # p\n  budget:\n    share: 50%\n", "\n", "\r\n"),
		},
		{
			"param on the last line",
			"apiVersion: tapyr/v1alpha1\nkind: Provider\nmetadata: { name: x, version: 0.1.0 }\nspec:\n  baseURL: '{{ .params.u | default \"http://a\" }}'\n  auth: { type: none }\n  params:\n    - name: u",
			"apiVersion: tapyr/v1beta1\nkind: Provider\nmetadata: { name: x, version: 0.1.0 }\nspec:\n  baseURL: '{u}'\n  auth: { type: none }\n  params:\n    - name: u\n      default: http://a",
		},
		{
			"entries on lines of a flow mapping",
			"apiVersion: tapyr/v1alpha1\nkind: Job\nmetadata: { name: j }\nspec: {\n  account: a,\n  role: metrics,\n  outputs: [],\n  template: t\n}\n",
			"apiVersion: tapyr/v1beta1\nkind: Job\nmetadata: { name: j }\nspec: {\n  account: a,\n  template: t\n}\n",
		},
		{
			"anchor used twice",
			"apiVersion: tapyr/v1alpha1\nkind: Scenario\nmetadata: { name: s }\nspec:\n  steps:\n    - at: 0s\n      errors: &e { routes: [\"/**\"], status: 503, ratio: 0.3 }\n    - { at: 1h, errors: *e }\n",
			"apiVersion: tapyr/v1beta1\nkind: Scenario\nmetadata: { name: s }\nspec:\n  steps:\n    - at: 0s\n      errors: &e { routes: [\"/**\"], status: 503, ratio: 30% }\n    - { at: 1h, errors: *e }\n",
		},
	}
	l := newTestLoader(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := migrate(t, l, "f.yaml", tt.in)
			if string(m.Data) != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", m.Data, tt.want)
			}
			if m.Changed() != (tt.in != tt.want) {
				t.Errorf("Changed() = %v", m.Changed())
			}
		})
	}
}

func TestMigrateErrors(t *testing.T) {
	const account = "apiVersion: tapyr/v1alpha1\nkind: Account\nmetadata: { name: a }\n"
	tests := []struct{ name, in, want string }{
		{"invalid YAML", "apiVersion: tapyr/v1alpha1\n  kind: Job\n", "f.yaml:2:3: invalid YAML"},
		{"invalid document", account + "spec: { provider: x, budgets: {} }\n", `f.yaml:4:22: spec.budgets: unknown field "budgets"`},
		{"unknown kind", "apiVersion: tapyr/v1alpha1\nkind: Thing\n", `unknown kind "Thing"`},
		{
			"no equivalent",
			"apiVersion: tapyr/v1alpha1\nkind: Provider\nmetadata: { name: x, version: 0.1.0 }\nspec:\n  baseURL: 'https://{{ if .params.eu }}eu{{ end }}.example.com'\n  params: [{ name: eu }]\n  auth: { type: none }\n",
			"f.yaml:5:12: spec.baseURL: this Go template has no equivalent",
		},
		{
			"value behind an alias",
			account + "spec:\n  provider: x\n  labels: { share: &s \"0.5\" }\n  budget: { <<: { share: 0.5 } }\n",
			"cannot replace this value with 50% in this text",
		},
		{
			"anchor used by two fields",
			"apiVersion: tapyr/v1alpha1\nkind: Provider\nmetadata: { name: x, version: 0.1.0 }\nspec:\n  baseURL: &u '{{ .params.u | default \"http://a\" }}'\n  params: [{ name: u, description: *u }]\n  auth: { type: none }\n",
			"cannot be converted in place",
		},
		{
			"value on two lines",
			"apiVersion: tapyr/v1alpha1\nkind: Provider\nmetadata: { name: x, version: 0.1.0 }\nspec:\n  baseURL: >-\n    {{ .params.u | default \"http://a\" }}\n  params: [{ name: u }]\n  auth: { type: none }\n",
			"cannot replace this value with {u} in this text",
		},
	}
	l := newTestLoader(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := l.Migrate("f.yaml", []byte(tt.in))
			if err == nil {
				t.Fatalf("converted:\n%s", m.Data)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v\nwant %s", err, tt.want)
			}
		})
	}
}

func TestMigrationDiff(t *testing.T) {
	number := func(prefix string, n int) []string {
		var out []string
		for i := range n {
			out = append(out, prefix+string(rune('a'+i))+"\n")
		}
		return out
	}
	before := slices.Concat([]string{"one\n"}, number("x", 7), []string{"two\n"}, number("y", 6), []string{"three\n", "four"})
	after := slices.Clone(before)
	after[0] = "ONE\n"
	after[8] = "two\nadded\n"
	after[15] = ""
	after[16] = "FOUR"
	m := &Migration{file: "f.yaml", before: before, after: after}
	want := `--- f.yaml
+++ f.yaml
@@ -1,4 +1,4 @@
-one
+ONE
 xa
 xb
 xc
@@ -6,12 +6,12 @@
 xe
 xf
 xg
 two
+added
 ya
 yb
 yc
 yd
 ye
 yf
-three
-four
\ No newline at end of file
+FOUR
\ No newline at end of file
`
	if diff := cmp.Diff(want, m.Diff()); diff != "" {
		t.Errorf("Diff() (-want +got):\n%s", diff)
	}
	if got := (&Migration{before: before, after: before}).Diff(); got != "" {
		t.Errorf("Diff() without a change = %q", got)
	}
}

func TestConvertedValues(t *testing.T) {
	for in, want := range map[string]string{
		"0": "0%", "1": "100%", "0.07": "7%", "0.29": "29%", "0.5": "50%", "0.125": "12.5%", "0.0001": "0.01%", "1e-05": "0.001%", "1.5": "150%",
	} {
		if got := percentText(json.Number(in)); got != want {
			t.Errorf("percentText(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{"0": "0B", "200": "200B", "1024": "1KiB", "1048576": "1MiB", "1500": "1500B"} {
		if got := sizeText(json.Number(in)); got != want {
			t.Errorf("sizeText(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{"300": "300", "2.5": "2.5", "1e+06": "1000000"} {
		if got := decimal(json.Number(in)); got != want {
			t.Errorf("decimal(%s) = %s, want %s", in, got, want)
		}
	}
}
