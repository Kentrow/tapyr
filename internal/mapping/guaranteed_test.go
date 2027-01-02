package mapping

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"cel.dev/cel-go/cel"

	"github.com/kentrow/tapyr/internal/guaranteed"
)

// contextNames name the contexts in the list of guaranteed names.
var contextNames = map[Context]string{
	ContextPage: "page", ContextItem: "item", ContextPost: "post",
	ContextParent: "parent", ContextRequest: "request", ContextResponse: "response",
}

// TestGuaranteedNames keeps the variables of every context, and the
// functions and macros of the expressions with their numbers of arguments
// (the receiver of a method counts as one).
func TestGuaranteedNames(t *testing.T) {
	env, err := NewEnv(0)
	if err != nil {
		t.Fatal(err)
	}
	// Operators have names such as _&&_ or @in; CEL itself guarantees them.
	word := regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.]*$`)
	names := guaranteed.Names{}
	for ctx := range contextVars {
		name, ok := contextNames[ctx]
		if !ok {
			t.Fatalf("context %d has no name", ctx)
		}
		for _, v := range contextVars[ctx] {
			names.Add("variable "+v, strings.ReplaceAll(varTypes[v].String(), ", ", ","), "context="+name)
		}
	}
	e := env.envs[ContextItem]
	for name, f := range e.Functions() {
		if !word.MatchString(name) {
			continue
		}
		for _, o := range f.OverloadDecls() {
			names.Add("function "+name, fmt.Sprintf("args=%d", len(o.ArgTypes())))
		}
	}
	for _, m := range e.Macros() {
		if word.MatchString(m.Function()) {
			names.Add("macro "+m.Function(), macroArgs(m))
		}
	}
	guaranteed.Check(t, "expressions.txt", names)
}

func macroArgs(m cel.Macro) string {
	if strings.Contains(m.MacroKey(), ":*:") {
		return "args=any"
	}
	n := m.ArgCount()
	if m.IsReceiverStyle() {
		n++
	}
	return fmt.Sprintf("args=%d", n)
}
