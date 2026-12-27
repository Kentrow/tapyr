package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kentrow/tapyr/internal/config"
)

// decodeValidateJSON decodes the single JSON object on stdout of
// validate --output json, and fails when stdout holds anything else.
func decodeValidateJSON(t *testing.T, stdout string) validateJSON {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var got validateJSON
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\nstdout:\n%s", err, stdout)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		t.Fatalf("stdout holds more than one JSON object (err=%v):\n%s", err, stdout)
	}
	return got
}

func TestValidateJSON(t *testing.T) {
	empty := t.TempDir()
	dropAll := t.TempDir()
	if err := os.WriteFile(filepath.Join(dropAll, "config.yaml"), []byte(`apiVersion: tapyr/v1beta1
kind: Account
metadata: { name: demo }
spec:
  provider: example-sim
  secrets: { apiKey: { env: TAPYR_EXAMPLE_API_KEY } }
---
apiVersion: tapyr/v1beta1
kind: Job
metadata: { name: devices }
spec: { account: demo, template: example-sim-devices }
---
apiVersion: tapyr/v1beta1
kind: Output
metadata: { name: prom }
spec:
  type: prometheus
  processing: [{ action: drop, sourceLabels: [__name__], regex: ".*" }]
`), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		env   map[string]string
		args  []string
		want  int
		check func(t *testing.T, got validateJSON)
	}{
		{
			name: "valid configuration",
			args: []string{"validate", "--config", examples, "--output", "json"},
			want: exitOK,
			check: func(t *testing.T, got validateJSON) {
				if !got.Valid || len(got.Errors) != 0 || len(got.Warnings) > 1 || len(got.Warnings) == 1 && !strings.Contains(got.Warnings[0].Message, "tapyr migrate") {
					t.Errorf("got valid=%v errors=%v warnings=%v", got.Valid, got.Errors, got.Warnings)
				}
				if !strings.Contains(got.Summary, "1 account, 3 jobs, 1 output") {
					t.Errorf("summary = %q", got.Summary)
				}
			},
		},
		{
			name: "invalid configuration keeps its position",
			args: []string{"validate", "--config", invalid, "--output", "json"},
			want: exitInvalidConfig,
			check: func(t *testing.T, got validateJSON) {
				if got.Valid || len(got.Errors) != 1 {
					t.Fatalf("got valid=%v errors=%v", got.Valid, got.Errors)
				}
				d := got.Errors[0]
				if !strings.HasSuffix(d.File, filepath.Join("testdata", "invalid.yaml")) || d.Line != 8 || d.Column != 3 ||
					d.Path != "spec.intervall" || !strings.Contains(d.Message, `unknown field "intervall"`) {
					t.Errorf("error = %+v", d)
				}
			},
		},
		{
			name: "several errors",
			args: []string{"validate", "--config", filepath.Join("testdata", "typos.yaml"), "--output", "json"},
			want: exitInvalidConfig,
			check: func(t *testing.T, got validateJSON) {
				if got.Valid || len(got.Errors) != 5 {
					t.Fatalf("got valid=%v errors=%v", got.Valid, got.Errors)
				}
				for _, d := range got.Errors {
					if d.File == "" || d.Line == 0 || d.Path == "" || d.Message == "" {
						t.Errorf("error misses a field: %+v", d)
					}
				}
				if !strings.Contains(got.Errors[0].Message, `unknown provider "meraki"`) {
					t.Errorf("first error = %+v", got.Errors[0])
				}
			},
		},
		{
			name: "CEL error keeps its position",
			args: []string{"validate", "--config", examples, "--config", filepath.Join("testdata", "bad-cel.yaml"), "--output", "json"},
			want: exitInvalidConfig,
			check: func(t *testing.T, got validateJSON) {
				if got.Valid || len(got.Errors) == 0 {
					t.Fatalf("got valid=%v errors=%v", got.Valid, got.Errors)
				}
				found := false
				for _, d := range got.Errors {
					if d.Line == 13 && d.Column == 16 && d.Path == "spec.extract.metrics[0].value" &&
						strings.Contains(d.Message, "undeclared reference to 'itme'") {
						found = true
					}
				}
				if !found {
					t.Errorf("no CEL error with its position in %v", got.Errors)
				}
			},
		},
		{
			name: "warning for a configuration without output",
			env:  map[string]string{"TAPYR_EXAMPLE_API_KEY": "sim-api-key"},
			args: []string{"validate", "--config", filepath.Join("testdata", "no-output.yaml"), "--output", "json"},
			want: exitOK,
			check: func(t *testing.T, got validateJSON) {
				if !got.Valid || len(got.Warnings) != 1 {
					t.Fatalf("got valid=%v warnings=%v", got.Valid, got.Warnings)
				}
				if !strings.Contains(got.Warnings[0].Message, "no Output document") {
					t.Errorf("warning = %+v", got.Warnings[0])
				}
				if !strings.Contains(got.Summary, "0 outputs") {
					t.Errorf("summary = %q", got.Summary)
				}
			},
		},
		{
			name: "warning for an empty configuration",
			args: []string{"validate", "--config", empty, "--output", "json"},
			want: exitOK,
			check: func(t *testing.T, got validateJSON) {
				if !got.Valid || len(got.Warnings) != 1 {
					t.Fatalf("got valid=%v warnings=%v", got.Valid, got.Warnings)
				}
				if !strings.Contains(got.Warnings[0].Message, "no configuration document found in "+empty) {
					t.Errorf("warning = %+v", got.Warnings[0])
				}
			},
		},
		{
			name: "warning for a job that is not collected",
			args: []string{"validate", "--config", dropAll, "--output", "json"},
			want: exitOK,
			check: func(t *testing.T, got validateJSON) {
				if !got.Valid || len(got.Warnings) == 0 {
					t.Fatalf("got valid=%v warnings=%v", got.Valid, got.Warnings)
				}
				found := false
				for _, w := range got.Warnings {
					if strings.Contains(w.Message, `job "devices" (account demo) is not collected`) {
						found = true
					}
				}
				if !found {
					t.Errorf("no not-collected warning in %v", got.Warnings)
				}
			},
		},
		{
			name: "check secrets reports unset variables",
			args: []string{"validate", "--config", examples, "--check-secrets", "--output", "json"},
			want: exitInvalidConfig,
			check: func(t *testing.T, got validateJSON) {
				if got.Valid || len(got.Errors) != 1 {
					t.Fatalf("got valid=%v errors=%v", got.Valid, got.Errors)
				}
				d := got.Errors[0]
				if !strings.HasSuffix(d.File, "config.yaml") || d.Path != "spec.secrets.apiKey" ||
					!strings.Contains(d.Message, "environment variable TAPYR_EXAMPLE_API_KEY is not set") {
					t.Errorf("error = %+v", d)
				}
			},
		},
		{
			name: "missing file is an error with only a file",
			args: []string{"validate", "--config", filepath.Join("testdata", "nope"), "--output", "json"},
			want: exitInvalidConfig,
			check: func(t *testing.T, got validateJSON) {
				if got.Valid || len(got.Errors) != 1 {
					t.Fatalf("got valid=%v errors=%v", got.Valid, got.Errors)
				}
				d := got.Errors[0]
				if d.File != filepath.Join("testdata", "nope") || d.Line != 0 || d.Column != 0 || d.Path != "" ||
					d.Message != "no such file or directory" {
					t.Errorf("error = %+v", d)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := execute(t, tt.env, tt.args...)
			if res.code != tt.want {
				t.Fatalf("exit code = %d, want %d\nstdout: %s\nstderr: %s", res.code, tt.want, res.stdout, res.stderr)
			}
			if res.stderr != "" {
				t.Fatalf("stderr = %q, want empty", res.stderr)
			}
			tt.check(t, decodeValidateJSON(t, res.stdout))
		})
	}
}

func TestValidateJSONUnknownOutput(t *testing.T) {
	res := execute(t, nil, "validate", "--config", examples, "--output", "yaml")
	if res.code != exitFailure || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stderr, `invalid --output "yaml" (want text or json)`) {
		t.Errorf("stderr = %q", res.stderr)
	}
}

func TestValidateTextUnchanged(t *testing.T) {
	res := execute(t, nil, "validate", "--config", invalid)
	if res.code != exitInvalidConfig || res.stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	for _, s := range []string{
		`testdata/invalid.yaml:8:3: spec.intervall: unknown field "intervall"`,
		"configuration is invalid: 1 error",
	} {
		if !strings.Contains(res.stderr, s) {
			t.Errorf("stderr does not contain %q:\n%s", s, res.stderr)
		}
	}
}

// TestSplitLoadError pins the exit code of a loader failure: a broken
// built-in package reports diagnostics, but it is an internal error
// (exit code 1), not a configuration error (exit code 2). The cause
// reaches splitLoadError wrapped in an exitError, and errors.As would
// unwrap through it to the diagnostics, so the exitError must win.
func TestSplitLoadError(t *testing.T) {
	brokenBuiltin := config.Diagnostics{{Message: "broken built-in package"}}
	// The exact error newLoader returns when provider.Builtin fails.
	loaderErr := &exitError{code: exitFailure, err: fmt.Errorf("loading built-in provider packages: %w", brokenBuiltin)}
	// loadConfigParts wraps it once more, as loadConfigParts does.
	wrapped := &exitError{code: exitFailure, err: loaderErr}
	cases := []struct {
		name     string
		err      error
		wantCode int
		wantDiag bool
	}{
		{"loader failure", loaderErr, exitFailure, false},
		{"loader failure wrapped by loadConfigParts", wrapped, exitFailure, false},
		{"bare diagnostics", brokenBuiltin, exitInvalidConfig, true},
		{"provider path failure", &exitError{code: exitInvalidConfig, err: errors.New("provider path")}, exitInvalidConfig, false},
		{"plain load failure", errors.New("unreadable file"), exitInvalidConfig, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			diags, exitErr := splitLoadError(c.err)
			if c.wantDiag {
				if diags == nil {
					t.Fatalf("diags = nil, want diagnostics")
				}
				return
			}
			if diags != nil {
				t.Fatalf("diags = %v, want nil (would report exit code 2)", diags)
			}
			if exitErr == nil {
				t.Fatalf("exitErr = nil, want exit code %d", c.wantCode)
			}
			if exitErr.code != c.wantCode {
				t.Fatalf("exit code = %d, want %d", exitErr.code, c.wantCode)
			}
		})
	}
}
