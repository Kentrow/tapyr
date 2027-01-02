package budget

import (
	"net/http"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/clock"
)

func TestExportRestore(t *testing.T) {
	limits := `    - { name: daily, type: quota, max: 10, window: { period: day }, scope: { by: [account] } }
    - { name: hourly, type: quota, max: 10, window: { rolling: 1h }, scope: { by: [account] } }
    - name: synced
      type: quota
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
      type: quota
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
      type: quota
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

// A provider window that does not follow the calendar (first-request
// windows, reset header) ends after the calendar boundary: a restart between
// the two keeps its consumption, its end and the block of an exhausted
// quota. The month of Teltonika RMS starts at the first request: after a
// restart past the 1st, Tapyr forgot an exhausted quota and took its own
// calls for external usage.
func TestRestoreWindowAcrossCalendar(t *testing.T) {
	limits := `    - name: daily
      type: quota
      max: 100
      window: { period: day }
      sync: { remainingHeader: X-Remaining, resetHeader: X-Reset }`
	// At 12:00, the window ends in 18 hours: at 06:00 the next day.
	end := epoch.Add(18 * time.Hour)
	for _, tt := range []struct {
		name      string
		remaining string
		restart   time.Duration // after epoch
		restored  int
		blocked   bool
	}{
		{"past midnight", "97", 15 * time.Hour, 1, false},
		{"past midnight, exhausted", "0", 15 * time.Hour, 1, true},
		{"past the reset", "0", 19 * time.Hour, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clk := clock.NewFake(epoch)
			before := newEngine(t, clk, limits, "")
			for range 3 {
				reserve(t, before, desc("a")).Done(Outcome{Status: 200})
			}
			reserve(t, before, desc("a")).Done(Outcome{Status: 200, Header: http.Header{"X-Remaining": {tt.remaining}, "X-Reset": {"64800"}}})
			entries := before.Export()

			clk.Set(epoch.Add(tt.restart))
			after := newEngine(t, clk, limits, "")
			if n := after.Restore(entries); n != tt.restored {
				t.Fatalf("restored %d entries, want %d", n, tt.restored)
			}
			if tt.restored == 1 {
				if q := after.Quotas(); len(q) != 1 || q[0].Used != 4 || !q[0].WindowEnd.Equal(end) {
					t.Errorf("quota after restore = %+v, want 4 used until %s", q, end)
				}
			}
			if tt.blocked {
				refusal(t, after, desc("a"), ReasonQuotaExhausted)
				clk.Set(end)
			}
			reserve(t, after, desc("a")).Done(Outcome{})
		})
	}
}

// The window end is missing in the state of Tapyr 0.10.2 and earlier, and
// stale when such a version ran again in between: the calendar decides, as
// it does for a limit without a reset header.
func TestRestoreWindowEndUnknown(t *testing.T) {
	const reset = `      sync: { resetHeader: X-Reset }`
	midnight := epoch.Add(12 * time.Hour)
	for _, tt := range []struct {
		name       string
		sync       string
		start, end time.Time
		restored   int
	}{
		{"missing, current", reset, midnight, time.Time{}, 1},
		{"missing, ended", reset, epoch, time.Time{}, 0},
		{"stale, current", reset, midnight.Add(time.Hour), midnight.Add(time.Hour), 1},
		{"no reset header, ended", "", epoch, midnight.Add(6 * time.Hour), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clk := clock.NewFake(midnight.Add(3 * time.Hour))
			e := newEngine(t, clk, `    - name: daily
      type: quota
      max: 10
      window: { period: day }
`+tt.sync, "")
			reserve(t, e, desc("a")).Done(Outcome{})
			entries := e.Export()
			entries[0].WindowStart, entries[0].WindowEnd = tt.start, tt.end
			after := newEngine(t, clk, `    - name: daily
      type: quota
      max: 10
      window: { period: day }
`+tt.sync, "")
			if n := after.Restore(entries); n != tt.restored {
				t.Fatalf("restored %d entries, want %d", n, tt.restored)
			}
			if q := after.Quotas(); tt.restored == 1 && !q[0].WindowEnd.Equal(midnight.Add(24*time.Hour)) {
				t.Errorf("window end = %s, want the calendar one", q[0].WindowEnd)
			}
		})
	}
}
