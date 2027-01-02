package state

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

func open(t *testing.T, path string) *SQLite {
	t.Helper()
	s, err := OpenSQLite(context.Background(), path, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMeta(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "nested", "tapyr.db"))
	if _, ok, err := s.Meta(ctx, "credential_salt"); ok || err != nil {
		t.Fatalf("Meta() on empty store = %v, %v", ok, err)
	}
	for _, v := range []string{"first", "second"} {
		if err := s.SetMeta(ctx, "credential_salt", v); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok, err := s.Meta(ctx, "credential_salt"); v != "second" || !ok || err != nil {
		t.Fatalf("Meta() = %q, %v, %v", v, ok, err)
	}
	if v, _, _ := s.Meta(ctx, "schema_version"); v != schemaVersion {
		t.Errorf("schema_version = %q", v)
	}
}

func TestLedgerRoundTrip(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tapyr.db")
	s := open(t, path)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	entries := []LedgerEntry{
		{
			Limit: "p/daily", Scope: "account=a", WindowStart: at, WindowEnd: at.Add(30 * time.Hour), Used: 42, Observed: true, ObservedRemaining: 900,
			ObservedMax: 1000, UsedAtObservation: 40, ExhaustedUntil: at.Add(time.Hour), Accounts: []string{"a"}, UpdatedAt: at,
		},
		{Limit: "p/rolling", Scope: "instance", Used: 0, Accounts: []string{"a", "b"}, Minutes: map[int64]int64{100: 3, 101: 1}, UpdatedAt: at},
	}
	if err := s.SaveLedger(ctx, entries); err != nil {
		t.Fatal(err)
	}
	// Updates replace entries, minutes included.
	entries[0].Used = 43
	entries[1].Minutes = map[int64]int64{102: 7}
	if err := s.SaveLedger(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenSQLite(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	got, err := ro.LoadLedger(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(entries, got); diff != "" {
		t.Errorf("ledger (-want +got):\n%s", diff)
	}
	if err := ro.SetMeta(ctx, "k", "v"); err == nil {
		t.Error("read-only store accepted a write")
	}
}

func TestOpenReadOnlyMissing(t *testing.T) {
	if _, err := OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "missing.db"), true); err == nil {
		t.Fatal("read-only open of a missing file succeeded")
	}
}

func TestRunHistory(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "tapyr.db"))
	start := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	for i := range RunsKept + 10 {
		r := RunRecord{
			Job: "devices", Instance: "devices", RunID: fmt.Sprintf("%06d", i), Started: start.Add(time.Duration(i) * time.Minute),
			Ended: start.Add(time.Duration(i)*time.Minute + time.Second), Result: "success", Requests: 3, Pages: 3, Items: 5, Samples: 16,
		}
		if err := s.AddRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddRun(ctx, RunRecord{Job: "sites", Instance: "sites", RunID: "x", Result: "failed", Error: "transient /sites: HTTP 503"}); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, "devices", "devices", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != RunsKept || runs[0].RunID != fmt.Sprintf("%06d", RunsKept+9) || runs[len(runs)-1].RunID != "000010" {
		t.Fatalf("kept %d runs, newest %s, oldest %s", len(runs), runs[0].RunID, runs[len(runs)-1].RunID)
	}
	if runs[0].Pages != 3 || !runs[0].Started.Equal(start.Add(time.Duration(RunsKept+9)*time.Minute)) {
		t.Errorf("run = %+v", runs[0])
	}
	sites, err := s.Runs(ctx, "sites", "sites", 5)
	if err != nil || len(sites) != 1 || sites[0].Error != "transient /sites: HTTP 503" {
		t.Fatalf("sites = %+v, %v", sites, err)
	}
}

func TestInventory(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "tapyr.db"))
	at := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	if _, _, ok, err := s.LoadInventory(ctx, "orgs"); ok || err != nil {
		t.Fatalf("empty store: %v %v", ok, err)
	}
	items := []InventoryItem{{Key: "b", Fields: []byte(`{"id":2}`)}, {Key: "a", Fields: []byte(`{"id":1}`)}}
	if err := s.SaveInventory(ctx, "orgs", items, at); err != nil {
		t.Fatal(err)
	}
	got, gotAt, ok, err := s.LoadInventory(ctx, "orgs")
	if err != nil || !ok || !gotAt.Equal(at) {
		t.Fatalf("LoadInventory = %v %v %v", gotAt, ok, err)
	}
	if diff := cmp.Diff(items, got); diff != "" {
		t.Errorf("items (-want +got):\n%s", diff)
	}
	// An empty inventory is remembered as such.
	if err := s.SaveInventory(ctx, "orgs", nil, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, gotAt, ok, _ = s.LoadInventory(ctx, "orgs")
	if !ok || len(got) != 0 || !gotAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("empty inventory = %v %v %v", got, gotAt, ok)
	}
	if err := s.DeleteInventory(ctx, "orgs"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.LoadInventory(ctx, "orgs"); ok {
		t.Fatal("inventory not deleted")
	}
}

func TestSeries(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tapyr.db")
	s := open(t, path)
	at := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	ts := at.Add(-time.Minute + 123*time.Nanosecond)
	key := "up\x00serial\xffSIM-1\xfe"
	snaps := []SeriesSnapshot{
		{Instance: "devices", LastSuccess: at, Series: []string{key}, Sent: map[string]map[string]time.Time{"remote": {key: ts}}},
		{Instance: "sites", LastSuccess: at, Sent: map[string]map[string]time.Time{}},
	}
	if err := s.SaveSeries(ctx, snaps, nil); err != nil {
		t.Fatal(err)
	}
	// Saving again replaces; removed instances are deleted.
	if err := s.SaveSeries(ctx, snaps[:1], []string{"sites"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path)
	got, err := s.LoadSeries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(snaps[:1], got); diff != "" {
		t.Errorf("LoadSeries() (-want +got):\n%s", diff)
	}
}

func TestTokens(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "tapyr.db"))
	expiry := time.Date(2026, 11, 2, 13, 0, 0, 0, time.UTC)
	if _, _, ok, err := s.LoadToken(ctx, "k"); ok || err != nil {
		t.Fatalf("empty store: %v %v", ok, err)
	}
	for _, tok := range []string{"\x01first", "\x01second"} {
		if err := s.SaveToken(ctx, "k", []byte(tok), expiry); err != nil {
			t.Fatal(err)
		}
	}
	got, exp, ok, err := s.LoadToken(ctx, "k")
	if err != nil || !ok || string(got) != "\x01second" || !exp.Equal(expiry) {
		t.Fatalf("LoadToken() = %q %v %v %v", got, exp, ok, err)
	}
	if err := s.DeleteToken(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.LoadToken(ctx, "k"); ok {
		t.Error("token not deleted")
	}
}

func TestAccumulators(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tapyr.db")
	s := open(t, path)
	key := "bytes_total\x00serial\xffSIM-1\xfe"
	snaps := []AccumulatorSnapshot{
		{Instance: "devices", Series: []Accumulated{{Series: key, Total: 1.5e12, Window: "2026-11-02T12:00:00Z"}}},
		{Instance: "uplinks", Series: []Accumulated{{Series: "a\x00", Total: 1, Window: "w1"}, {Series: "b\x00", Total: 2, Window: "w1"}}},
	}
	if err := s.SaveAccumulators(ctx, snaps, nil); err != nil {
		t.Fatal(err)
	}
	// Replacing an instance and removing another.
	if err := s.SaveAccumulators(ctx, []AccumulatorSnapshot{{Instance: "devices", Series: []Accumulated{{Series: key, Total: 2e12, Window: "w2"}}}},
		[]string{"uplinks"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open(t, path)
	got, err := s.LoadAccumulators(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []AccumulatorSnapshot{{Instance: "devices", Series: []Accumulated{{Series: key, Total: 2e12, Window: "w2"}}}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("accumulators (-want +got):\n%s", diff)
	}
	if err := s.Ping(ctx); err != nil {
		t.Error(err)
	}
}

// TestRunsOfJob returns the runs of every instance of a job, newest first.
func TestRunsOfJob(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "tapyr.db"))
	for i, inst := range []string{"devices[org=1]", "devices[org=2]", "devices[org=1]", "sites"} {
		job := "devices"
		if inst == "sites" {
			job = "sites"
		}
		if err := s.AddRun(ctx, RunRecord{Job: job, Instance: inst, RunID: fmt.Sprintf("%06d", i), Result: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.RunsOfJob(ctx, "devices", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].RunID != "000002" || runs[1].RunID != "000001" || runs[1].Instance != "devices[org=2]" {
		t.Errorf("runs = %+v", runs)
	}
}

// TestSchemaVersion refuses a state store written by another schema
// version, instead of reading it wrongly.
// TestRunErrorDetails checks the error details of a run: kept and read
// back, added in place to a store written before them (keeping its runs
// and its schema version), and read as defaults from such a store opened
// read-only.
func TestRunErrorDetails(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, time.November, 3, 9, 0, 0, 0, time.UTC)
	failed := RunRecord{
		Job: "devices", Instance: "devices", RunID: "2", Started: at, Ended: at.Add(time.Second), Result: "skipped_budget",
		Error: "budget refused: quota_exhausted", ErrorClass: "quota_exhausted", ErrorSubject: "daily", ErrorUntil: at.Add(15 * time.Hour),
	}

	// A store of the first schema, with one run.
	path := filepath.Join(t.TempDir(), "tapyr.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO meta VALUES ('schema_version', '1')`,
		`CREATE TABLE runs (id INTEGER PRIMARY KEY AUTOINCREMENT, job TEXT NOT NULL, instance TEXT NOT NULL,
			run_id TEXT NOT NULL, started INTEGER NOT NULL, ended INTEGER NOT NULL, result TEXT NOT NULL,
			requests INTEGER NOT NULL, retries INTEGER NOT NULL, pages INTEGER NOT NULL, items INTEGER NOT NULL,
			samples INTEGER NOT NULL, error TEXT NOT NULL)`,
		`INSERT INTO runs (job, instance, run_id, started, ended, result, requests, retries, pages, items, samples, error)
			VALUES ('devices', 'devices', '1', 0, 0, 'failed', 1, 0, 0, 0, 0, 'auth /sites: HTTP 401')`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenSQLite(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	if runs, err := ro.Runs(ctx, "devices", "devices", 5); err != nil || len(runs) != 1 || runs[0].Error != "auth /sites: HTTP 401" || runs[0].ErrorClass != "" {
		t.Fatalf("read-only, before the new columns: %+v, %v", runs, err)
	}
	_ = ro.Close()

	s := open(t, path)
	if err := s.AddRun(ctx, failed); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, "devices", "devices", 5)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if diff := cmp.Diff(failed, runs[0]); diff != "" {
		t.Errorf("run read back (-want +got):\n%s", diff)
	}
	if runs[1].ErrorClass != "" || runs[1].ErrorStatus != 0 || !runs[1].ErrorUntil.IsZero() {
		t.Errorf("earlier run: %+v", runs[1])
	}
	if v, _, _ := s.Meta(ctx, "schema_version"); v != schemaVersion {
		t.Errorf("schema_version = %q", v)
	}
	// Opening again leaves the columns as they are.
	_ = s.Close()
	open(t, path)
}

func TestSchemaVersion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tapyr.db")
	s := open(t, path)
	if v, ok, err := s.Meta(ctx, "schema_version"); err != nil || !ok || v != schemaVersion {
		t.Fatalf("schema_version = %q, %v, %v", v, ok, err)
	}
	if err := s.SetMeta(ctx, "schema_version", "99"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSQLite(ctx, path, false); err == nil || !strings.Contains(err.Error(), "unsupported state schema version 99 (want 1)") {
		t.Errorf("OpenSQLite() = %v", err)
	}
}

// TestLedgerWritesChanges checks that SaveLedger writes only what changed
// since its last save, and stays exact: the first save of a process
// replaces what a previous process left, minutes changed in place are seen,
// and a failed save is written again in full.
func TestLedgerWritesChanges(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "tapyr.db")
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	load := func(s *SQLite) []LedgerEntry {
		t.Helper()
		got, err := s.LoadLedger(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	// A previous process left minutes 1 to 3.
	prev := open(t, path)
	stale := []LedgerEntry{{Limit: "p/daily", Scope: "account=a", Used: 6, Minutes: map[int64]int64{1: 1, 2: 2, 3: 3}, UpdatedAt: at}}
	if err := prev.SaveLedger(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if err := prev.Close(); err != nil {
		t.Fatal(err)
	}

	// The first save of the next process replaces them.
	s := open(t, path)
	defer s.Close()
	minutes := map[int64]int64{3: 5, 4: 1}
	entries := []LedgerEntry{{Limit: "p/daily", Scope: "account=a", Used: 6, Minutes: minutes, UpdatedAt: at}}
	if err := s.SaveLedger(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(entries, load(s)); diff != "" {
		t.Errorf("after the first save (-want +got):\n%s", diff)
	}

	// Minutes changed in place, as the engine may hand the same map again.
	minutes[4] = 2
	minutes[5] = 1
	delete(minutes, 3)
	entries[0].Used = 3
	if err := s.SaveLedger(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(entries, load(s)); diff != "" {
		t.Errorf("after changes in place (-want +got):\n%s", diff)
	}

	// An unchanged entry is not written again: a row removed behind the
	// store's back stays removed.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM ledger_minutes WHERE minute = 5`); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveLedger(ctx, entries); err != nil {
		t.Fatal(err)
	}
	if got := load(s); len(got) != 1 || got[0].Minutes[5] != 0 {
		t.Errorf("an unchanged entry was written again: %+v", got)
	}
	minutes[5] = 1 // put the store back in line with the database for the rest of the test
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ledger_minutes (limit_id, scope, minute, count) VALUES ('p/daily', 'account=a', 5, 1)`); err != nil {
		t.Fatal(err)
	}

	// A failed save leaves nothing behind in the store's memory: the next
	// one writes the same changes.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	changed := []LedgerEntry{{Limit: "p/daily", Scope: "account=a", Used: 9, Minutes: map[int64]int64{6: 9}, UpdatedAt: at.Add(time.Minute)}}
	if err := s.SaveLedger(canceled, changed); err == nil {
		t.Fatal("a save with a canceled context succeeded")
	}
	if err := s.SaveLedger(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(changed, load(s)); diff != "" {
		t.Errorf("after a failed save (-want +got):\n%s", diff)
	}
}

// TestFileMode checks that the database and its journal are readable by
// their owner only, those of an earlier Tapyr included.
func TestFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file modes")
	}
	path := filepath.Join(t.TempDir(), "tapyr.db")
	files := []string{path, path + "-wal", path + "-shm"}
	check := func(when string) {
		t.Helper()
		for _, p := range files {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if mode := fi.Mode().Perm(); mode != 0o600 {
				t.Errorf("%s: %s has mode %o, want 600", when, filepath.Base(p), mode)
			}
		}
	}
	ctx := context.Background()
	s := open(t, path)
	if err := s.SetMeta(ctx, "k", "v"); err != nil {
		t.Fatal(err)
	}
	check("created")
	for _, p := range files {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Read-only, the files of another process are left alone.
	ro, err := OpenSQLite(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = ro.Close()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("read-only: %v, %v", fi.Mode(), err)
	}
	again := open(t, path)
	if v, ok, err := again.Meta(ctx, "k"); err != nil || !ok || v != "v" {
		t.Fatalf("Meta() = %q, %v, %v", v, ok, err)
	}
	check("restricted")
}

// TestLedgerWindowEnd checks the store of an earlier Tapyr, whose ledger has
// no window end: read-only it reads as unknown, and the column is added in
// place without a new schema version, so that the earlier Tapyr still writes
// its own columns.
func TestLedgerWindowEnd(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	entry := LedgerEntry{Limit: "p/monthly", Scope: "instance", WindowStart: at, Used: 7, Accounts: []string{"a"}, UpdatedAt: at}
	path := filepath.Join(t.TempDir(), "tapyr.db")
	s := open(t, path)
	if err := s.SaveLedger(ctx, []LedgerEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE ledger DROP COLUMN window_end`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	ro, err := OpenSQLite(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ro.LoadLedger(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]LedgerEntry{entry}, got); diff != "" {
		t.Errorf("read-only, before the new column (-want +got):\n%s", diff)
	}
	_ = ro.Close()

	s = open(t, path)
	entry.WindowEnd = at.AddDate(0, 1, 16)
	if err := s.SaveLedger(ctx, []LedgerEntry{entry}); err != nil {
		t.Fatal(err)
	}
	if got, err = s.LoadLedger(ctx); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]LedgerEntry{entry}, got); diff != "" {
		t.Errorf("after the new column (-want +got):\n%s", diff)
	}
	if v, _, _ := s.Meta(ctx, "schema_version"); v != schemaVersion {
		t.Errorf("schema_version = %q", v)
	}
	// What Tapyr 0.10.2 writes: every column but the new one.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ledger (limit_id, scope, window_start, used, observed,
		observed_remaining, observed_max, used_at_observation, exhausted_until, accounts, updated_at)
		VALUES ('p/other', 'instance', 0, 1, 0, 0, 0, 0, 0, '[]', 0)`); err != nil {
		t.Errorf("an earlier Tapyr no longer writes the ledger: %v", err)
	}
}
