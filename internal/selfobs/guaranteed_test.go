package selfobs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/kentrow/tapyr/internal/buildinfo"
	"github.com/kentrow/tapyr/internal/guaranteed"
)

// TestGuaranteedNames keeps the self-metrics with their types and labels,
// and checks that the tables of the spec say the same.
func TestGuaranteedNames(t *testing.T) {
	m := NewMetrics(buildinfo.Get(), fullState)
	recordEvents(m)
	families, err := m.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := guaranteed.Names{}
	for _, f := range families {
		if !strings.HasPrefix(f.GetName(), "tapyr_") {
			continue
		}
		names.Add(f.GetName(), strings.ToLower(f.GetType().String()))
		for _, l := range f.GetMetric()[0].GetLabel() {
			names.Add(f.GetName(), "label="+l.GetName())
		}
	}

	// Gather leaves out a metric without a value: every metric declared must
	// have one here.
	descs := make(chan *prometheus.Desc)
	go func() {
		m.reg.Describe(descs)
		close(descs)
	}()
	fqName := regexp.MustCompile(`fqName: "(tapyr_[^"]+)"`)
	for d := range descs {
		if n := fqName.FindStringSubmatch(d.String()); n != nil && names[n[1]] == nil {
			t.Errorf("%s has no value in this test: add one to recordEvents or fullState", n[1])
		}
	}

	spec, err := os.ReadFile(filepath.Join("..", "..", "docs", "spec", "07-self-observability.md"))
	if err != nil {
		t.Fatal(err)
	}
	documented := guaranteed.Names{}
	for _, r := range regexp.MustCompile("(?m)^\\| `(tapyr_[a-z0-9_]+)` \\| ([a-z]+) \\|([^|]*)\\|").FindAllStringSubmatch(string(spec), -1) {
		documented.Add(r[1], r[2])
		for l := range strings.SplitSeq(r[3], ",") {
			if l = strings.TrimSpace(l); l != "" {
				documented.Add(r[1], "label="+l)
			}
		}
	}
	if d := cmp.Diff(names, documented); d != "" {
		t.Errorf("docs/spec/07-self-observability.md does not describe the metrics as they are (-code +spec):\n%s", d)
	}
	guaranteed.Check(t, "self-metrics.txt", names)
}
