package budget

import (
	"net/http"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/clock"
)

func TestExportRestore(t *testing.T) {
	limits := `    - { name: daily, kind: quota, max: 10, window: { period: day }, scope: { by: [account] } }
    - { name: hourly, kind: quota, max: 10, window: { rolling: 1h }, scope: { by: [account] } }
    - name: synced
      kind: quota
      max: auto
      initialMax: 100
      window: { period: day }
      sync: { limitHeader: X-Limit, remainingHeader: X-Remaining }`
	clk := clock.NewFake(epoch)
	before := newEngine(t, clk, limits, "")
	for range 5 {
		reserve(t, before, desc("b")).Done(Outcome{Status: 200, Header: http.Header{"X-Limit": {"500"}, "X-Remaining": {"300"}}})
	}
	entries := before.Export()
	if len(entries) != 3 {
		t.Fatalf("exported %d entries", len(entries))
	}

	// A restart in the same window keeps the consumption: b (share 0.5) has
	// 5 usable (reserve floor(0.5) = 0) and already used them all.
	clk.Advance(30 * time.Minute)
	after := newEngine(t, clk, limits, "")
	if n := after.Restore(entries); n != 3 {
		t.Fatalf("restored %d entries", n)
	}
	refusal(t, after, desc("b"), ReasonQuotaExhausted)
	q := after.Quotas()
	if q[2].Limit != "synced" || q[2].Max != 500 || q[2].ObservedRemaining != 300 {
		t.Errorf("synced quota after restore = %+v", q[2])
	}

	// After the day ends the fixed windows are discarded, and the rolling
	// minutes have expired.
	clk.Set(epoch.Add(13 * time.Hour))
	fresh := newEngine(t, clk, limits, "")
	if n := fresh.Restore(entries); n != 1 {
		t.Fatalf("restored %d entries after the window, want only the rolling one", n)
	}
	reserve(t, fresh, desc("b")).Done(Outcome{})
	if n := fresh.Restore(append(entries, entries[0])); n < 1 {
		t.Error("restore of known entries failed")
	}
}

// A fixed window rolled at a provider reset starts at that reset rather
// than at the calendar boundary (reset header, first-request windows): a
// restart in that window must keep its consumption, not take it for a window
// that has ended. Seen on the demo: a restart lost the monthly count of
// teltonika-rms, whose relative reset header put the window start 250 ms
// after midnight, and the consumption of Tapyr before the restart then
// counted as external usage.
func TestRestoreWindowStartedAtReset(t *testing.T) {
	limits := `    - name: daily
      kind: quota
      max: 10
      window: { period: day }
      scope: { by: [account] }
      sync: { resetHeader: X-Reset }`
	clk := clock.NewFake(epoch.Add(250 * time.Millisecond))
	before := newEngine(t, clk, limits, "")
	// The provider says its window resets in 12 hours: at 00:00:00.250.
	reserve(t, before, desc("a")).Done(Outcome{Status: 200, Header: http.Header{"X-Reset": {"43200"}}})
	clk.Set(epoch.Add(13 * time.Hour))
	for range 3 {
		reserve(t, before, desc("a")).Done(Outcome{Status: 200})
	}
	entries := before.Export()
	if len(entries) != 1 || entries[0].WindowStart.Equal(epoch.Add(12*time.Hour)) {
		t.Fatalf("exported %+v, want one entry whose window starts at the reset", entries)
	}

	clk.Advance(time.Hour)
	after := newEngine(t, clk, limits, "")
	if n := after.Restore(entries); n != 1 {
		t.Fatalf("restored %d entries, want 1", n)
	}
	if q := after.Quotas(); len(q) != 1 || q[0].Used != 3 {
		t.Errorf("quota after restore = %+v, want 3 used", q)
	}

	// The next day the entry belongs to a window that has ended.
	clk.Set(epoch.Add(37 * time.Hour))
	if n := newEngine(t, clk, limits, "").Restore(entries); n != 0 {
		t.Errorf("restored %d entries of a window that has ended", n)
	}
}

// Versions up to 0.9.0 carried the block of an exhausted quota to the next
// window and persisted it, next to a remaining count above zero: a restart
// drops such a block, and keeps the one of a quota really exhausted.
func TestRestoreExhaustion(t *testing.T) {
	limits := `    - name: monthly
      kind: quota
      max: 100
      window: { period: month }
      sync: { remainingHeader: X-Remaining }`
	for _, tt := range []struct {
		name      string
		remaining int64
		blocked   bool
	}{{"stale block", 98, false}, {"exhausted", 0, true}} {
		t.Run(tt.name, func(t *testing.T) {
			clk := clock.NewFake(epoch)
			before := newEngine(t, clk, limits, "")
			reserve(t, before, desc("a")).Done(Outcome{Status: 200, Header: http.Header{"X-Remaining": {"0"}}})
			entries := before.Export()
			entries[0].ObservedRemaining = tt.remaining

			after := newEngine(t, clk, limits, "")
			if n := after.Restore(entries); n != 1 {
				t.Fatalf("restored %d entries, want 1", n)
			}
			if tt.blocked {
				refusal(t, after, desc("a"), ReasonQuotaExhausted)
				return
			}
			reserve(t, after, desc("a")).Done(Outcome{})
		})
	}
}
