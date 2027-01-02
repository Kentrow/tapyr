package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/kentrow/tapyr/internal/buildinfo"
)

func TestVersionText(t *testing.T) {
	info := buildinfo.Get()
	want := fmt.Sprintf("tapyr %s\n  revision: %s\n  go:       %s\n  platform: %s\n",
		info.Version, info.Revision, info.GoVersion, info.Platform)
	tests := []struct {
		name string
		args []string
	}{
		{"default", []string{"version"}},
		{"explicit text", []string{"version", "--output", "text"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := execute(t, nil, tt.args...)
			if res.code != exitOK || res.stderr != "" {
				t.Fatalf("exit %d, stderr: %q", res.code, res.stderr)
			}
			if res.stdout != want {
				t.Errorf("stdout = %q, want %q", res.stdout, want)
			}
		})
	}
}

func TestVersionJSON(t *testing.T) {
	res := execute(t, nil, "version", "--output", "json")
	if res.code != exitOK || res.stderr != "" {
		t.Fatalf("exit %d, stderr: %q", res.code, res.stderr)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(res.stdout), &got); err != nil {
		t.Fatal(err)
	}
	info := buildinfo.Get()
	want := map[string]string{
		"version":    info.Version,
		"revision":   info.Revision,
		"go_version": info.GoVersion,
		"platform":   info.Platform,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("version --output json (-want +got):\n%s", diff)
	}
}
