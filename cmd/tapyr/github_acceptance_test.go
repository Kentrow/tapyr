package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/clock"
)

// TestRateLimitedByForbidden runs the github package against a simulator
// that answers 403 over the hourly quota, as GitHub does: another client of
// the user spends the whole quota at 1h30. Tapyr recognizes the 403 with
// errors.rateLimited.when, stops until the reset at 2h instead of insisting,
// and resumes. It is also the end-to-end test of a quota that opens again
// after an exhausted window with a reset header.
func TestRateLimitedByForbidden(t *testing.T) {
	if testing.Short() {
		t.Skip("3 simulated hours")
	}
	start := time.Date(2026, time.November, 2, 9, 0, 0, 0, time.UTC)
	clk := clock.NewFake(start)
	simAddr, stopSim := backgroundWith(t, nil, clk, "sim", "--provider", "github", "--scenario", "hour-burst")
	defer stopSim()
	dir := t.TempDir()
	config := fmt.Sprintf(`apiVersion: tapyr/v1alpha1
kind: Account
metadata: { name: gh }
spec:
  provider: github
  params: { baseURL: "http://%s" }
  secrets: { token: { env: TAPYR_GH_TOKEN } }
---
apiVersion: tapyr/v1alpha1
kind: Job
metadata: { name: workflow-runs }
spec: { account: gh, template: github-workflow-runs }
---
apiVersion: tapyr/v1alpha1
kind: Output
metadata: { name: prom }
spec: { type: prometheus }
---
apiVersion: tapyr/v1alpha1
kind: Settings
metadata: { name: gh }
spec:
  server: { listen: "127.0.0.1:0" }
  state: { path: %q }
  collection: { jitter: 0%% }
  log: { format: text }
`, simAddr, filepath.Join(dir, "tapyr.db"))
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var inFlight, instances atomic.Int64
	addr, stopRun := backgroundHooks(t, map[string]string{"TAPYR_GH_TOKEN": "sim-github-token"}, &env{
		clock:       clk,
		onRun:       func(d int) { inFlight.Add(int64(d)) },
		onInstances: func(n int) { instances.Store(int64(n)) },
	}, "run", "--config", dir)
	advance := func(until time.Duration) {
		for clk.Now().Before(start.Add(until)) {
			deadline := time.Now().Add(10 * time.Second)
			for !collectorIdle(clk, &inFlight, &instances) && time.Now().Before(deadline) {
				time.Sleep(100 * time.Microsecond)
			}
			clk.Advance(5 * time.Second)
		}
	}
	type counts struct {
		refused int64
		runs    int64
	}
	sample := func() counts {
		_, body := httpGet(t, "http://"+simAddr+"/_sim/status")
		var status struct {
			Stats struct {
				Refused map[string]int64 `json:"rate_limited"`
				Routes  map[string]int64 `json:"routes"`
			} `json:"stats"`
		}
		if err := json.Unmarshal([]byte(body), &status); err != nil {
			t.Fatal(err)
		}
		return counts{status.Stats.Refused["quota_exhausted"], status.Stats.Routes["GET /repos/{owner}/{repo}/actions/runs"]}
	}
	advance(89 * time.Minute)
	before := sample()
	advance(120 * time.Minute)
	during := sample()
	// The replan at the reset restores the intervals: it reads the run
	// history in real time, during which the clock must not advance.
	restored := `tapyr_job_effective_interval_seconds{account="gh",job="workflow-runs",provider="github"} 300`
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, body := httpGet(t, "http://"+addr+"/metrics/self"); strings.Contains(body, restored) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the interval of the workflow runs is not restored at the reset")
		}
	}
	advance(180 * time.Minute)
	after := sample()
	t.Logf("before the burst %+v, at the reset %+v, an hour later %+v", before, during, after)
	res := stopRun()
	if res.code != exitOK {
		t.Fatalf("run exited with %d:\n%s", res.code, tail(res.stderr, 40))
	}
	// 4 repositories with an inventory, every 5 minutes.
	if before.refused != 0 || before.runs < 65 {
		t.Errorf("before the burst: %+v, want about 72 requests and no refusal", before)
	}
	// The first 403 tells that nothing remains until the reset: only the
	// requests already on their way are refused too.
	if n := during.refused; n == 0 || n > 4 {
		t.Errorf("%d requests refused by the API during the burst, want 1 to 4", n)
	}
	if after.refused != during.refused || after.runs-during.runs < 40 {
		t.Errorf("after the reset: %+v, want about 48 more requests and no refusal", after)
	}
	if !strings.Contains(res.stderr, `msg="rate limited"`) {
		t.Error("the 403 was not taken for rate limiting")
	}
	if t.Failed() {
		t.Logf("logs:\n%s", tail(res.stderr, 60))
	}
}
