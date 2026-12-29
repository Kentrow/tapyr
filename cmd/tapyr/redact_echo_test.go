package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/clock"
)

// TestEchoedSecrets runs tapyr run and tapyr record against an API and a
// remote write backend that send back the credentials they receive, in every
// form: JSON-escaped, in the URL of a Link header, as a basic Authorization
// header, and across the end of the excerpt quoted by an error. None of them
// reaches the status API, the debug endpoint, the logs or a recording.
func TestEchoedSecrets(t *testing.T) {
	const user, password, writeToken = "echo-user", `s3cr&t"pass/word+0123456789`, "remote-write-token-0123456789"
	basic := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		w.Header().Set("Link", `</ok?`+url.Values{"key": {pass}}.Encode()+`>; rel="self"`)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"note": "you sent " + pass, "header": r.Header.Get("Authorization"), "wifi_password": "home-wifi"})
	})
	// The secret starts before the 200th character and ends after it.
	mux.HandleFunc("GET /cut", func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, strings.Repeat("x", 188)+" "+pass)
	})
	mux.HandleFunc("POST /write", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, "invalid token "+r.Header.Get("X-Scope-Token")+strings.Repeat("y", 220)+r.Header.Get("X-Scope-Token"))
	})
	api := httptest.NewServer(mux)
	defer api.Close()

	dir := t.TempDir()
	config := fmt.Sprintf(`apiVersion: tapyr/v1beta1
kind: Provider
metadata: { name: echo, version: 0.1.0 }
spec:
  baseURL: %[1]q
  secrets: [{ name: user, required: true }, { name: password, required: true }]
  auth: { type: basic, basic: { username: { secret: user }, password: { secret: password } } }
---
apiVersion: tapyr/v1beta1
kind: Account
metadata: { name: echo }
spec: { provider: echo, secrets: { user: { env: TAPYR_ECHO_USER }, password: { env: TAPYR_ECHO_PASSWORD } } }
---
apiVersion: tapyr/v1beta1
kind: Job
metadata: { name: ok }
spec:
  account: echo
  interval: 1m
  request: { path: /ok }
  extract:
    items: "[response.body]"
    metrics: [{ name: echo_up, value: "1.0" }]
---
apiVersion: tapyr/v1beta1
kind: Job
metadata: { name: cut }
spec:
  account: echo
  interval: 1m
  request: { path: /cut }
  extract:
    items: "[response.body]"
    metrics: [{ name: echo_cut, value: "1.0" }]
---
apiVersion: tapyr/v1beta1
kind: Output
metadata: { name: push }
spec:
  type: remoteWrite
  remoteWrite: { url: "%[1]s/write", headers: { X-Scope-Token: { env: TAPYR_ECHO_WRITE } } }
  queue: { flushInterval: 100ms }
---
apiVersion: tapyr/v1beta1
kind: Settings
metadata: { name: echo }
spec:
  server: { listen: "127.0.0.1:0", debug: { enabled: true } }
  collection: { jitter: 0%% }
  state: { path: %[2]q }
  log: { format: json, level: debug }
`, api.URL, filepath.Join(dir, "tapyr.db"))
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{"TAPYR_ECHO_USER": user, "TAPYR_ECHO_PASSWORD": password, "TAPYR_ECHO_WRITE": writeToken}
	// The parts of the secrets that no encoding changes, the beginning of a
	// cut one included.
	clean := func(where, text string) {
		t.Helper()
		for _, leak := range []string{"s3cr", "word", "0123456789", basic, basic[:12], "remote-write-token", "remote-w"} {
			if strings.Contains(strings.NewReplacer("wifi_password", "", "TAPYR_ECHO_PASSWORD", "").Replace(text), leak) {
				t.Errorf("%s holds a secret (%q):\n%s", where, leak, text)
				return
			}
		}
	}

	addr, stop := background(t, vars, "run", "--config", dir)
	for path, want := range map[string]string{
		"/api/v1/debug/jobs/ok/last":  "you sent [REDACTED]",
		"/api/v1/jobs/cut/runs":       "HTTP 400",
		"/api/v1/debug/jobs/cut/last": "HTTP 400",
		"/api/v1/outputs":             "invalid token [REDACTED]",
		"/api/v1/accounts":            "echo",
	} {
		var body string
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, body = httpGet(t, "http://"+addr+path); strings.Contains(body, want) {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("%s does not contain %q: %s", path, want, body)
				break
			}
		}
		clean(path, body)
	}
	clean("the log", stop().stderr)

	out := filepath.Join(t.TempDir(), "recording")
	res := executeWith(t, vars, clock.Real(), "record", "--config", dir, "--job", "ok", "--job", "cut", "--out", out)
	clean("the output of tapyr record", res.stdout+res.stderr)
	files := map[string]string{}
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		files[filepath.Base(p)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		clean(name, content)
	}
	if page := files["001.json"]; !strings.Contains(page, "you sent [REDACTED]") || !strings.Contains(page, `"wifi_password": "redacted"`) {
		t.Errorf("001.json:\n%s", page)
	}
	if !strings.Contains(files["index.yaml"], "HTTP 400") || !strings.Contains(files["report.txt"], "wifi_password") {
		t.Errorf("index.yaml:\n%s\nreport.txt:\n%s", files["index.yaml"], files["report.txt"])
	}
}
