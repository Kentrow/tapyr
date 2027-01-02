package main

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/kentrow/tapyr/internal/buildinfo"
)

func newVersionCmd(e *env) *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version, revision and Go version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if format != "text" && format != "json" {
				return &exitError{code: exitFailure, err: fmt.Errorf("invalid --output %q (want text or json)", format)}
			}

			info := buildinfo.Get()

			if format == "json" {
				return printVersionJSON(e, info)
			}

			_, err := fmt.Fprintf(e.stdout, "tapyr %s\n  revision: %s\n  go:       %s\n  platform: %s\n",
				info.Version, info.Revision, info.GoVersion, info.Platform)
			return err
		},
	}

	cmd.Flags().StringVar(&format, "output", "text", "output format: text or json")

	return cmd
}

type versionJSON struct {
	Version   string `json:"version"`
	Revision  string `json:"revision"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

func printVersionJSON(e *env, info buildinfo.Info) error {
	out := versionJSON{
		Version:   info.Version,
		Revision:  info.Revision,
		GoVersion: info.GoVersion,
		Platform:  info.Platform,
	}

	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
