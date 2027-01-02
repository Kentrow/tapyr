package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/kentrow/tapyr/internal/config"
	"github.com/kentrow/tapyr/internal/guaranteed"
)

// TestGuaranteedNames keeps the names of the command line, of the JSON it
// prints, of the Helm chart and of the provider packages (see
// docs/compatibility.md). The packages of the other surfaces have a test of
// the same name.
func TestGuaranteedNames(t *testing.T) {
	t.Run("commands", guaranteedCommands)
	t.Run("json", guaranteedJSON)
	t.Run("chart", guaranteedChart)
	t.Run("packages", guaranteedPackages)
}

// walkCommands calls f on every command but help and completion, which
// cobra provides.
func walkCommands(c *cobra.Command, f func(*cobra.Command)) {
	f(c)
	for _, sub := range c.Commands() {
		if sub.Name() != "help" && sub.Name() != "completion" {
			walkCommands(sub, f)
		}
	}
}

func testRoot() *cobra.Command {
	return newRootCmd(&env{lookupEnv: func(string) (string, bool) { return "", false }})
}

// guaranteedCommands lists the commands with their options, hidden and
// deprecated ones included, the exit codes and the environment variables.
func guaranteedCommands(t *testing.T) {
	names := guaranteed.Names{}
	walkCommands(testRoot(), func(c *cobra.Command) {
		names.Add(c.CommandPath())
		for _, a := range c.Aliases {
			names.Add(c.CommandPath(), "alias="+a)
		}
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if f.Name == "help" || c.HasParent() && c.InheritedFlags().Lookup(f.Name) != nil {
				return
			}
			name := c.CommandPath() + " --" + f.Name
			names.Add(name, f.Value.Type())
			if f.Shorthand != "" {
				names.Add(name, "short=-"+f.Shorthand)
			}
			if f.DefValue != "" && f.DefValue != "[]" {
				names.Add(name, "default="+f.DefValue)
			}
		})
	})
	for name, code := range map[string]int{
		"success": exitOK, "failure": exitFailure, "invalid configuration": exitInvalidConfig, "infeasible plan": exitInfeasible,
	} {
		names.Add("exit code "+strconv.Itoa(code), name)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	getenv := regexp.MustCompile(`\.getenv\("([A-Z_]+)"\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range getenv.FindAllStringSubmatch(string(data), -1) {
			names.Add("variable " + m[1])
		}
	}
	guaranteed.Check(t, "commands.txt", names)
}

// jsonOutputs are the types printed by the commands with --output json.
var jsonOutputs = map[string]reflect.Type{
	"tapyr plan":          reflect.TypeFor[planJSON](),
	"tapyr provider list": reflect.TypeFor[catalogJSON](),
	"tapyr provider show": reflect.TypeFor[catalogProvider](),
	"tapyr validate":      reflect.TypeFor[validateJSON](),
	"tapyr version":       reflect.TypeFor[versionJSON](),
}

func guaranteedJSON(t *testing.T) {
	names := guaranteed.Names{}
	walkCommands(testRoot(), func(c *cobra.Command) {
		if f := c.Flags().Lookup("output"); f == nil || !strings.Contains(f.Usage, "json") {
			return
		}
		typ, ok := jsonOutputs[c.CommandPath()]
		if !ok {
			t.Errorf("%s has an output in JSON: add its type to jsonOutputs", c.CommandPath())
			return
		}
		at := c.CommandPath() + " "
		addJSONType(t, names, at, typ)
		delete(names, at)
	})
	guaranteed.Check(t, "json-outputs.txt", names)
}

// addJSONType adds the fields encoding/json writes for a type.
func addJSONType(t *testing.T, names guaranteed.Names, at string, typ reflect.Type) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Pointer:
		addJSONType(t, names, at, typ.Elem())
	case reflect.Struct:
		if reflect.PointerTo(typ).Implements(reflect.TypeFor[json.Marshaler]()) {
			t.Fatalf("%s: %s writes its own JSON", at, typ)
		}
		names.Add(at, "object")
		for f := range typ.Fields() {
			tag, options, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || tag == "-" {
				continue
			}
			if tag == "" {
				t.Fatalf("%s: %s.%s has no JSON name", at, typ, f.Name)
			}
			field := at + "." + tag
			if !strings.Contains(options, "omitempty") && !strings.Contains(options, "omitzero") {
				names.Add(field, "always")
			}
			addJSONType(t, names, field, f.Type)
		}
	case reflect.Slice:
		names.Add(at, "array")
		addJSONType(t, names, at+"[]", typ.Elem())
	case reflect.Map:
		names.Add(at, "object")
		addJSONType(t, names, at+".*", typ.Elem())
	case reflect.Bool:
		names.Add(at, "boolean")
	case reflect.String:
		names.Add(at, "string")
	case reflect.Int, reflect.Int64:
		names.Add(at, "integer")
	case reflect.Float64:
		names.Add(at, "number")
	default:
		t.Fatalf("%s: unexpected type %s", at, typ)
	}
}

// guaranteedChart lists the values of the Helm chart. Its schema refuses a
// value it does not know, so it knows them all; the defaults come from
// values.yaml.
func guaranteedChart(t *testing.T) {
	chart := filepath.Join("..", "..", "charts", "tapyr")
	data, err := os.ReadFile(filepath.Join(chart, "values.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema, values map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if data, err = os.ReadFile(filepath.Join(chart, "values.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	names := guaranteed.Names{}
	if err := names.AddSchema("values", schema, schema, guaranteed.Input); err != nil {
		t.Fatal(err)
	}
	var defaults func(at string, v any)
	defaults = func(at string, v any) {
		if names[at] == nil {
			return // below a value the chart passes on as it is, such as resources
		}
		if m, ok := v.(map[string]any); ok {
			for k, v := range m {
				defaults(at+"."+k, v)
			}
			return
		}
		if _, ok := v.([]any); ok || v == "" {
			return
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		names.Add(at, "default="+strings.Trim(string(b), `"`))
	}
	defaults("values", values)
	guaranteed.Check(t, "helm-values.txt", names)
}

// guaranteedPackages lists what a configuration and a dashboard use of the
// packages validated on a real platform: the others are not guaranteed.
func guaranteedPackages(t *testing.T) {
	_, builtin, err := newLoader()
	if err != nil {
		t.Fatal(err)
	}
	names := guaranteed.Names{}
	for _, pkg := range builtin {
		if v := pkg.Provider.Metadata.Validation; v == nil || v.Status != "real-platform" {
			continue
		}
		at := string(pkg.Provider.Metadata.Name)
		names.Add(at)
		c := catalogEntry(listedPackage{pkg: pkg, builtin: true})
		for kind, params := range map[string][]catalogParam{"param": c.Params, "secret": c.Secrets} {
			for _, p := range params {
				name := at + " " + kind + " " + string(p.Name)
				names.Add(name)
				if !p.Required {
					names.Add(name, "optional")
				}
				if p.Default != "" {
					names.Add(name, "default="+p.Default)
				}
			}
		}
		for _, tpl := range c.Templates {
			names.Add(at+" template "+string(tpl.Name), "interval="+tpl.DefaultInterval)
		}
		for _, tpl := range pkg.JobTemplates {
			addMetrics(names, at+" metric ", tpl.Spec.Extract)
		}
	}
	guaranteed.Check(t, "provider-packages.txt", names)
}

func addMetrics(names guaranteed.Names, at string, e *config.Extract) {
	if e == nil {
		return
	}
	add := func(name string, typ config.MetricType, unit string, labels map[string]config.Expr) {
		if typ == "" {
			typ = config.MetricGauge
		}
		names.Add(at+name, string(typ))
		if unit != "" {
			names.Add(at+name, "unit="+unit)
		}
		for l := range labels {
			names.Add(at+name, "label="+l)
		}
	}
	for _, m := range slices.Concat(e.Metrics, e.RunMetrics) {
		add(m.Name, m.Type, m.Unit, m.Labels)
	}
	for _, m := range e.Info {
		add(m.Name, config.MetricGauge, "", m.Labels)
	}
}
