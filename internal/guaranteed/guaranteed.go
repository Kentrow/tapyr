// Package guaranteed keeps the lists of the names a 1.x version guarantees
// (ADR 0020, docs/compatibility.md) in agreement with the code. It is test
// support: the TestGuaranteedNames of each package builds the names of its
// surface from the code, and Check compares them with the committed list,
// in the directory compatibility of the repository.
//
// A list has one name per line, followed by what is guaranteed about it:
//
//	tapyr_budget_used: gauge label=limit label=provider label=scope
//
// A name or an attribute of the list that the code no longer has fails the
// test. What the code has in addition is allowed, and must join the list.
package guaranteed

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dir is the directory of the lists, from the root of the repository.
const dir = "compatibility"

var update = flag.Bool("update-names", false, "add the new names to the lists of guaranteed names")

// Names are the names of a surface, each with its guaranteed attributes.
type Names map[string][]string

// Add records a name with its attributes. Attributes added to a name
// already there complete it.
func (n Names) Add(name string, attrs ...string) {
	all := n[name]
	for _, a := range attrs {
		a = strings.Join(strings.Fields(a), "_")
		if a != "" && !slices.Contains(all, a) {
			all = append(all, a)
		}
	}
	slices.Sort(all)
	n[name] = all
}

// Check fails the test when the code no longer has a name or an attribute
// of a list, or when the list lacks a name of the code. With -update-names
// (make compatibility), the additions are written to the list; what
// disappeared never is: removing it takes an edit of the list by hand.
func Check(t *testing.T, list string, current Names) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, dir, list)
	data, err := os.ReadFile(path)
	if err != nil && (!*update || !errors.Is(err, fs.ErrNotExist)) {
		t.Fatal(err)
	}
	header, frozen, err := parse(string(data))
	if err != nil {
		t.Fatalf("%s/%s: %v", dir, list, err)
	}
	gone, added := compare(frozen, current)
	for _, g := range gone {
		t.Errorf("%s/%s: %s", dir, list, g)
	}
	if len(gone) > 0 {
		t.Errorf("docs/compatibility.md guarantees these names: keep them working (see \"How something is removed\")." +
			" When the change is allowed, edit the list by hand and say why in the pull request")
	}
	if len(added) == 0 {
		return
	}
	if !*update {
		t.Errorf("%s/%s lacks names, to review before they are guaranteed, then add with make compatibility:\n  %s",
			dir, list, strings.Join(added, "\n  "))
		return
	}
	if err := os.WriteFile(path, []byte(header+render(merge(frozen, current))), 0o600); err != nil {
		t.Fatal(err)
	}
}

// compare returns what the list guarantees and the code no longer has, and
// what the code has in addition.
func compare(frozen, current Names) (gone, added []string) {
	for _, name := range slices.Sorted(maps.Keys(frozen)) {
		now, ok := current[name]
		if !ok {
			gone = append(gone, name+" is gone")
			continue
		}
		if lost := missing(frozen[name], now); len(lost) > 0 {
			gone = append(gone, fmt.Sprintf("%s lost %q, and is now %q", name, strings.Join(lost, " "), strings.Join(now, " ")))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(current)) {
		before, ok := frozen[name]
		switch extra := missing(current[name], before); {
		case !ok:
			added = append(added, line(name, current[name]))
		case len(extra) > 0:
			added = append(added, fmt.Sprintf("%s: + %s", name, strings.Join(extra, " ")))
		}
	}
	return gone, added
}

// merge adds the names and the attributes of the code to the list. A name
// that lost an attribute stays as it was: it has changed, not grown.
func merge(frozen, current Names) Names {
	out := maps.Clone(frozen)
	for name, attrs := range current {
		if len(missing(frozen[name], attrs)) == 0 {
			out[name] = attrs
		}
	}
	return out
}

// missing returns the elements of want that got lacks.
func missing(want, got []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(got, w) {
			out = append(out, w)
		}
	}
	return out
}

func line(name string, attrs []string) string {
	if len(attrs) == 0 {
		return name
	}
	return name + ": " + strings.Join(attrs, " ")
}

func render(n Names) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(n)) {
		b.WriteString(line(name, n[name]) + "\n")
	}
	return b.String()
}

// parse reads a list, and the comments at its top.
func parse(data string) (header string, names Names, err error) {
	names = Names{}
	for l := range strings.Lines(data) {
		if strings.HasPrefix(l, "#") || strings.TrimSpace(l) == "" {
			header += l
			continue
		}
		name, attrs, _ := strings.Cut(strings.TrimSpace(l), ": ")
		if _, dup := names[name]; dup {
			return "", nil, fmt.Errorf("%s is listed twice", name)
		}
		names.Add(name, strings.Fields(attrs)...)
	}
	return header, names, nil
}

// repositoryRoot returns the closest parent directory with a go.mod.
func repositoryRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", errors.New("no go.mod in the parent directories")
		}
		d = parent
	}
}
