package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/clock"
	"github.com/kentrow/tapyr/internal/state"
)

// TestShutdownSavesStateFirst is a regression test: on shutdown, the state
// store was saved after the outputs had sent their last samples, within the
// same 30 seconds. With a backend that did not answer, nothing was left for
// the state store: the requests counted since the last periodic save (up to
// 5 seconds) were forgotten. The state store is saved before the backend is
// asked for anything.
func TestShutdownSavesStateFirst(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tapyr.db")
	saved := make(chan int64, 16)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var used int64
		if store, err := state.OpenSQLite(context.Background(), dbPath, true); err == nil {
			entries, _ := store.LoadLedger(context.Background())
			for _, e := range entries {
				if strings.HasSuffix(e.Limit, "/daily") {
					used += e.Used
				}
			}
			_ = store.Close()
		}
		saved <- used
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	clk := clock.NewFake(time.Date(2026, time.December, 29, 9, 0, 0, 0, time.UTC))
	simAddr, stopSim := backgroundWith(t, nil, clk, "sim", "--provider", "example-sim")
	defer stopSim()
	config := fmt.Sprintf(`apiVersion: tapyr/v1beta1
kind: Account
metadata: { name: lab }
spec:
  provider: example-sim
  params: { baseURL: "http://%s/api/v1" }
  secrets: { apiKey: { env: TAPYR_LAB_API_KEY } }
---
apiVersion: tapyr/v1beta1
kind: Job
metadata: { name: devices }
spec: { account: lab, template: example-sim-devices }
---
apiVersion: tapyr/v1beta1
kind: Output
metadata: { name: backend }
spec:
  type: remoteWrite
  remoteWrite: { url: %q }
  queue: { flushInterval: 1m }
---
apiVersion: tapyr/v1beta1
kind: Settings
metadata: { name: shutdown }
spec:
  server: { listen: "127.0.0.1:0" }
  state: { path: %q }
  collection: { jitter: 0%% }
  log: { format: text }
`, simAddr, backend.URL, dbPath)
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	// The first run starts at once. The clock then stands still: neither the
	// periodic save nor the output has anything to do before the shutdown.
	var runs atomic.Int64
	_, stop := backgroundHooks(t, map[string]string{"TAPYR_LAB_API_KEY": "sim-api-key"}, &env{
		clock: clk,
		onRun: func(d int) {
			if d < 0 {
				runs.Add(1)
			}
		},
	}, "run", "--config", path)
	waitUntil(t, 20*time.Second, "the first run", func() bool { return runs.Load() > 0 })
	if res := stop(); res.code != exitOK {
		t.Fatalf("run exited with %d:\n%s", res.code, tail(res.stderr, 20))
	}
	select {
	case used := <-saved:
		// The devices take 3 pages.
		if used != 3 {
			t.Errorf("%d requests in the state store when the output sends its last samples, want 3", used)
		}
	default:
		t.Fatal("the output sent nothing on shutdown")
	}
}
