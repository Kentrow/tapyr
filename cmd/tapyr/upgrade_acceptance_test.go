package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/klauspost/compress/snappy"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/kentrow/tapyr/internal/clock"
)

// upgradeSim finds the provider and the simulator address of an account,
// upgradeBackend the address of the push output.
var (
	upgradeSim     = regexp.MustCompile(`(?s)  provider: (\S+)\n.*?(127\.0\.0\.1:\d+)`)
	upgradeSerial  = regexp.MustCompile(`SIM-\d+`)
	upgradeBackend = regexp.MustCompile(`remoteWrite: \{ url: "http://([^/]+)/`)
)

// TestUpgrade starts Tapyr on what each released minor version left behind
// (testdata/upgrade, written by scripts/upgrade-fixture.sh with the binary
// of the release): its configuration, its state store and its disk buffers.
// Everything the old version paid for or cannot get again is kept: quota
// counts, single-use refresh tokens, reconstructed counters, run history,
// inventories, buffered samples. Then the configuration is converted with
// tapyr migrate, and Tapyr restarts on the same state.
func TestUpgrade(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("testdata", "upgrade", "v*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no fixture: %v", err)
	}
	env, err := os.ReadFile(filepath.Join("testdata", "upgrade", "env"))
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{}
	for line := range strings.Lines(string(env)) {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(line, "#") {
			vars[k] = v
		}
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			t.Parallel()
			testUpgrade(t, dir, maps.Clone(vars))
		})
	}
}

func testUpgrade(t *testing.T, fixture string, vars map[string]string) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tapyr.db")
	loadDump(t, filepath.Join(fixture, "state.sql.gz"), dbPath)
	before := readUpgradeState(t, dbPath)
	buffers := 0
	if _, err := os.Stat(filepath.Join(fixture, "buffer")); err == nil {
		buffers = 1
		if err := os.CopyFS(filepath.Join(dir, "buffer"), os.DirFS(filepath.Join(fixture, "buffer"))); err != nil {
			t.Fatal(err)
		}
	}

	// Tapyr starts again one minute after the last write of the old one.
	clk := clock.NewFake(before.last.Add(time.Minute))
	data, err := os.ReadFile(filepath.Join(fixture, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sims := map[string]string{} // provider -> address
	network := &upgradeNetwork{addrs: map[string]string{}}
	for _, m := range upgradeSim.FindAllStringSubmatch(string(data), -1) {
		addr, stop := backgroundWith(t, nil, clk, "sim", "--provider", m[1])
		defer stop()
		sims[m[1]], network.addrs[m[2]] = addr, addr
	}
	// The old simulators rotated the refresh token once: the new ones do
	// the same, and know the pair in the state store. The bootstrap token
	// of the environment is spent.
	spent := map[string]int64{}
	for provider, path := range map[string]string{"aruba-central-classic": "/oauth2/token", "example-oauth": "/oauth/token"} {
		addr, ok := sims[provider]
		if !ok {
			continue
		}
		form := url.Values{
			"grant_type": {"refresh_token"}, "refresh_token": {"sim-refresh-token"},
			"client_id": {"sim-client"}, "client_secret": {"sim-client-secret"},
		}
		// Aruba Central reads the query, OAuth servers the body.
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+path+"?"+form.Encode(), strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: rotating the refresh token: HTTP %d", provider, resp.StatusCode)
		}
		spent[provider] = 1
	}
	// The backend is back: it keeps what it receives.
	var mu sync.Mutex
	var received [][]byte
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if data, err := io.ReadAll(r.Body); err == nil {
			if raw, err := snappy.Decode(nil, data); err == nil {
				mu.Lock()
				received = append(received, raw)
				mu.Unlock()
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	if m := upgradeBackend.FindSubmatch(data); m != nil {
		network.addrs[string(m[1])] = strings.TrimPrefix(backend.URL, "http://")
	}
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var exposed exposition
	collect := func(d time.Duration) result {
		t.Helper()
		var inFlight, instances atomic.Int64
		addr, stop := backgroundHooks(t, vars, &env{
			clock:       clk,
			client:      &http.Client{Transport: network},
			onRun:       func(d int) { inFlight.Add(int64(d)) },
			onInstances: func(n int) { instances.Store(int64(n)) },
		}, "run", "--config", path)
		// Until no run waits on the clock: a shutdown lets them finish.
		// Then until no run has waited on the clock for a few seconds: a
		// shutdown lets the runs finish, and the logout of the routers
		// needs a rate token.
		for until, quiet := clk.Now().Add(d), 0; ; clk.Advance(time.Second) {
			waitUpgradeIdle(t, clk, network, &inFlight, &instances, buffers)
			if quiet++; inFlight.Load() > 0 {
				quiet = 0
			}
			if quiet >= 3 && !clk.Now().Before(until) {
				break
			}
		}
		if _, ready := httpGet(t, "http://"+addr+"/readyz"); !strings.Contains(ready, `"ready":true`) {
			t.Errorf("/readyz = %s", ready)
		}
		_, body := httpGet(t, "http://"+addr+"/metrics")
		exposed = parseExposition(t, body)
		res := stop()
		if res.code != exitOK {
			t.Fatalf("run exited with %d:\n%s", res.code, tail(res.stderr, 20))
		}
		if failed := grepLines(res.stderr, "run failed"); failed != "" {
			t.Errorf("runs failed:\n%s", failed)
		}
		return res
	}

	collect(2 * time.Minute)
	upgraded := readUpgradeState(t, dbPath)
	checkUpgrade(t, before, upgraded, exposed)
	// Every quota counts on from where the old version stopped.
	for key, old := range before.ledger {
		got := upgraded.ledger[key]
		if !strings.Contains(key, "/daily ") && !strings.Contains(key, "/monthly ") || got.window != old.window {
			continue
		}
		provider, _, _ := strings.Cut(key, "/")
		if want := old.used + simRequests(t, sims[provider]) - spent[provider]; got.used != want {
			t.Errorf("%s: %d requests counted, want %d (%d before the upgrade)", key, got.used, want, old.used)
		}
	}
	if buffers > 0 {
		// The timestamp of a sample in a remote write request (field 2).
		sample := protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), uint64(before.lastUsage.UnixMilli()))
		mu.Lock()
		found := false
		for _, body := range received {
			found = found || bytes.Contains(body, sample)
		}
		mu.Unlock()
		if !found {
			t.Errorf("the samples buffered by the old version did not reach the backend (%d requests)", len(received))
		}
	}

	// tapyr migrate, then a restart on the same state.
	if res := executeWith(t, vars, clk, "migrate", "--write", path); res.code != exitOK {
		t.Fatalf("migrate exited with %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
	res := collect(time.Minute)
	if strings.Contains(res.stderr, "tapyr migrate") {
		t.Errorf("still deprecated after tapyr migrate:\n%s", grepLines(res.stderr, "tapyr migrate"))
	}
	checkUpgrade(t, upgraded, readUpgradeState(t, dbPath), exposed)
}

// upgradeNetwork sends the requests for the addresses of a fixture to the
// servers of the test: the configuration keeps its addresses, which are part
// of the keys of the state store.
type upgradeNetwork struct {
	addrs    map[string]string
	inFlight atomic.Int64
}

func (n *upgradeNetwork) RoundTrip(req *http.Request) (*http.Response, error) {
	n.inFlight.Add(1)
	defer n.inFlight.Add(-1)
	addr, ok := n.addrs[req.URL.Host]
	if !ok {
		return nil, fmt.Errorf("no server for %s", req.URL.Host)
	}
	req = req.Clone(req.Context())
	req.URL.Host = addr
	return http.DefaultTransport.RoundTrip(req)
}

// waitUpgradeIdle waits until the collector can only make progress when the
// clock advances: see clockBound. A disk buffer adds a ticker, and a queue
// with samples to send a timer of its own: there can be more timers than
// expected, so a request in flight is looked for too.
func waitUpgradeIdle(t *testing.T, clk *clock.Fake, network *upgradeNetwork, inFlight, instances *atomic.Int64, buffers int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for int64(clk.Waiters()) < instances.Load()+2+2*inFlight.Load()+int64(buffers) || network.inFlight.Load() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("collector not idle: %d runs in flight, %d timers, %d instances", inFlight.Load(), clk.Waiters(), instances.Load())
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// upgradeState is what an upgrade must keep of a state store.
type upgradeState struct {
	meta      map[string]string
	ledger    map[string]ledgerCount // provider/limit scope
	tokens    map[string]string
	inventory map[string]string
	totals    map[string]float64 // reconstructed counters by serial
	runs      []string           // oldest first
	usage     int                // runs of lab-usage
	jobs      map[string]int     // successful runs per job without fan-out
	last      time.Time
	lastUsage time.Time // last sample of lab-usage
}

type ledgerCount struct{ window, used int64 }

func checkUpgrade(t *testing.T, before, after upgradeState, exposed exposition) {
	t.Helper()
	if diff := cmp.Diff(before.meta, after.meta); diff != "" {
		t.Errorf("meta (-before +after):\n%s", diff)
	}
	if diff := cmp.Diff(before.tokens, after.tokens); diff != "" {
		t.Errorf("valid tokens replaced (-before +after):\n%s", diff)
	}
	if diff := cmp.Diff(before.inventory, after.inventory); diff != "" {
		t.Errorf("inventory (-before +after):\n%s", diff)
	}
	if n := len(before.runs); len(after.runs) <= n {
		t.Errorf("%d runs, %d before the upgrade", len(after.runs), n)
	} else if diff := cmp.Diff(before.runs, after.runs[:n]); diff != "" {
		t.Errorf("run history (-before +after):\n%s", diff)
	}
	for job, n := range before.jobs {
		if after.jobs[job] <= n {
			t.Errorf("job %s did not run after the upgrade", job)
		}
	}
	// Each run of lab-usage adds the clients of the device to its counter.
	runs := after.usage - before.usage
	for serial, total := range before.totals {
		want := total + float64(runs)*exposed.sum("example_device_clients", "serial", serial)
		if got := exposed.sum("lab_clients_total", "serial", serial); after.totals[serial] != want || got != want {
			t.Errorf("counter of %s = %v, exposed as %v, want %v (%v before the upgrade, %d runs since)",
				serial, after.totals[serial], got, want, total, runs)
		}
	}
	if len(before.totals) == 0 || len(before.tokens) == 0 || len(before.ledger) == 0 || len(before.inventory) == 0 {
		t.Errorf("incomplete fixture: %d counters, %d tokens, %d quotas, %d inventory rows",
			len(before.totals), len(before.tokens), len(before.ledger), len(before.inventory))
	}
}

// loadDump creates the state store of a fixture.
func loadDump(t *testing.T, dump, path string) {
	t.Helper()
	f, err := os.Open(dump)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	statements, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(context.Background(), string(statements)); err != nil {
		t.Fatalf("%s: %v", dump, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// readUpgradeState reads a state store with SQL: the code under test does
// not check itself.
func readUpgradeState(t *testing.T, path string) upgradeState {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rows := func(query string) [][]string {
		t.Helper()
		r, err := db.QueryContext(context.Background(), query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		defer func() { _ = r.Close() }()
		cols, err := r.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out [][]string
		for r.Next() {
			row, dest := make([]string, len(cols)), make([]any, len(cols))
			for i := range row {
				dest[i] = &row[i]
			}
			if err := r.Scan(dest...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			out = append(out, row)
		}
		if err := r.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	number := func(s string) int64 {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	pairs := func(query string) map[string]string {
		out := map[string]string{}
		for _, r := range rows(query) {
			out[r[0]] = r[1]
		}
		return out
	}
	s := upgradeState{
		meta:      pairs(`SELECT key, value FROM meta`),
		tokens:    pairs(`SELECT key, hex(token) FROM tokens`),
		inventory: pairs(`SELECT instance || ' ' || key, fields FROM inventory`),
		ledger:    map[string]ledgerCount{}, totals: map[string]float64{}, jobs: map[string]int{},
	}
	for _, r := range rows(`SELECT limit_id || ' ' || scope, window_start, used FROM ledger`) {
		s.ledger[r[0]] = ledgerCount{window: number(r[1]), used: number(r[2])}
	}
	for _, r := range rows(`SELECT series, total, window FROM accumulators`) {
		if s.totals[upgradeSerial.FindString(r[0])], err = strconv.ParseFloat(r[1], 64); err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339Nano, r[2])
		if err != nil {
			t.Fatal(err)
		}
		s.lastUsage = at
	}
	for _, r := range rows(`SELECT job, instance, run_id, started, ended, result, requests, samples FROM runs ORDER BY id`) {
		s.runs = append(s.runs, strings.Join(r, " "))
		// The first run of a fan-out instance waits for its place in the
		// interval, an hour or more for some jobs.
		if r[5] == "success" && r[0] == r[1] {
			s.jobs[r[0]]++
		}
		if r[0] == "lab-usage" {
			s.usage++
		}
		if at := time.UnixMilli(number(r[4])).UTC(); at.After(s.last) {
			s.last = at
		}
	}
	return s
}

// simRequests returns the requests a simulator granted.
func simRequests(t *testing.T, addr string) int64 {
	t.Helper()
	_, body := httpGet(t, "http://"+addr+"/_sim/status")
	var status struct {
		Stats struct {
			Routes map[string]int64 `json:"routes"`
		} `json:"stats"`
	}
	if err := json.Unmarshal([]byte(body), &status); err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, c := range status.Stats.Routes {
		n += c
	}
	return n
}
