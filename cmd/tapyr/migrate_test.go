package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kentrow/tapyr/internal/clock"
)

const (
	oldAccount = "apiVersion: tapyr/v1alpha1 # v\nkind: Account\nmetadata: { name: a }\nspec: { provider: example-sim, budget: { share: 0.5 }, secrets: { apiKey: { env: K } } }\n"
	newAccount = "apiVersion: tapyr/v1beta1 # v\nkind: Account\nmetadata: { name: a }\nspec: { provider: example-sim, budget: { share: 50% }, secrets: { apiKey: { env: K } } }\n"
	// noEquivalent holds a template tapyr/v1beta1 cannot say.
	noEquivalent = "apiVersion: tapyr/v1alpha1\nkind: Provider\nmetadata: { name: p, version: 0.1.0 }\nspec:\n  baseURL: 'http://{{ if .params.a }}a{{ end }}'\n  params: [{ name: a }]\n  auth: { type: none }\n"
)

func TestMigrate(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	account := write("account.yaml", oldAccount, 0o640)
	write("compose.yaml", "services: {}\n", 0o600)

	// The changes, without writing.
	res := execute(t, nil, "migrate", dir)
	if res.code != exitOK || !strings.Contains(res.stdout, "-apiVersion: tapyr/v1alpha1 # v\n") || !strings.Contains(res.stdout, "+apiVersion: tapyr/v1beta1 # v\n") {
		t.Fatalf("exit %d\n%s%s", res.code, res.stdout, res.stderr)
	}
	if want := "1 of 2 files to convert: run the same command with --write to change them\n"; res.stderr != want {
		t.Errorf("stderr = %q, want %q", res.stderr, want)
	}
	if read(account) != oldAccount {
		t.Fatal("the file changed without --write")
	}

	// A file that cannot be converted stays, the others are converted.
	provider := write("provider.yaml", noEquivalent, 0o600)
	res = execute(t, nil, "migrate", "--write", dir)
	if res.code != exitInvalidConfig || res.stdout != "converted "+account+"\n" ||
		!strings.Contains(res.stderr, provider+":5:12: spec.baseURL: this Go template has no equivalent") || !strings.Contains(res.stderr, "1 file not converted") {
		t.Errorf("exit %d\n%s%s", res.code, res.stdout, res.stderr)
	}
	if got := read(account); got != newAccount {
		t.Errorf("converted file:\n%s", got)
	}
	if read(provider) != noEquivalent {
		t.Error("the file that cannot be converted changed")
	}
	if info, err := os.Stat(account); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode of the converted file: %v, %v", info.Mode(), err)
	}

	// Nothing more to do.
	res = execute(t, nil, "migrate", account)
	if res.code != exitOK || res.stdout != "" || !strings.HasPrefix(res.stderr, "nothing to convert") {
		t.Errorf("exit %d\n%s%s", res.code, res.stdout, res.stderr)
	}
}

func TestMigrateStdin(t *testing.T) {
	migrate := func(in string, args ...string) (int, string, string) {
		var stdout, stderr strings.Builder
		code := run(t.Context(), append([]string{"migrate"}, args...), &env{
			stdin: strings.NewReader(in), stdout: &stdout, stderr: &stderr, clock: clock.Real(),
			lookupEnv: func(string) (string, bool) { return "", false },
		})
		return code, stdout.String(), stderr.String()
	}
	if code, stdout, stderr := migrate(oldAccount, "-"); code != exitOK || stdout != newAccount || stderr != "" {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := migrate(noEquivalent, "-"); code != exitInvalidConfig || stdout != "" || !strings.Contains(stderr, "<stdin>:5:12") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if code, _, _ := migrate("", "-", "--write"); code != exitFailure {
		t.Errorf("- with --write: exit %d", code)
	}
}
