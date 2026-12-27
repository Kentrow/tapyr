package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/kentrow/tapyr/internal/config"
)

func newMigrateCmd(e *env) *cobra.Command {
	var write bool
	cmd := &cobra.Command{
		Use:   "migrate <path>...",
		Short: "Convert configuration files to the current format",
		Long: "Convert files of a previous version of the format to " + config.APIVersion + ",\n" +
			"configuration files and provider packages alike. Paths are files, or\n" +
			"directories scanned recursively for *.yaml and *.yml files. The text is\n" +
			"edited in place: comments, order and layout stay.\n\n" +
			"The changes are printed as a diff and nothing is written, unless --write is\n" +
			"given. With - the file is read from standard input and the result is\n" +
			"written to standard output.\n\n" +
			"A file that cannot be converted is left as it is and reported, and the\n" +
			"others are still converted. Exit code 2 when there is such a file.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			loader, err := config.NewLoader()
			if err != nil {
				return &exitError{code: exitFailure, err: err}
			}
			if slices.Contains(args, "-") {
				if len(args) > 1 || write {
					return &exitError{code: exitFailure, err: errors.New("- takes no other path and no --write")}
				}
				return migrateStdin(e, loader)
			}
			return migrateFiles(e, loader, args, write)
		},
	}
	cmd.Flags().BoolVar(&write, "write", false, "write the converted files instead of printing the changes")
	return cmd
}

func migrateStdin(e *env, loader *config.Loader) error {
	var data []byte
	if e.stdin != nil {
		var err error
		if data, err = io.ReadAll(e.stdin); err != nil {
			return &exitError{code: exitFailure, err: fmt.Errorf("reading standard input: %w", err)}
		}
	}
	m, err := loader.Migrate("<stdin>", data)
	if err != nil {
		return migrateProblems(e, err)
	}
	printMigrateWarnings(e, m)
	_, err = e.stdout.Write(m.Data)
	return err
}

func migrateFiles(e *env, loader *config.Loader, paths []string, write bool) error {
	files, problems := config.ListFiles(paths)
	changed := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return &exitError{code: exitFailure, err: err}
		}
		m, err := loader.Migrate(file, data)
		if err != nil {
			diags, ok := errors.AsType[config.Diagnostics](err)
			if !ok {
				return &exitError{code: exitFailure, err: err}
			}
			problems = append(problems, diags...)
			continue
		}
		printMigrateWarnings(e, m)
		if !m.Changed() {
			continue
		}
		changed++
		if !write {
			if _, err := io.WriteString(e.stdout, m.Diff()); err != nil {
				return err
			}
			continue
		}
		// WriteFile keeps the permissions of a file that exists.
		if err := os.WriteFile(file, m.Data, 0o600); err != nil { //nolint:gosec // G703: the files the user names on the command line.
			return &exitError{code: exitFailure, err: err}
		}
		if _, err := fmt.Fprintf(e.stdout, "converted %s\n", file); err != nil {
			return err
		}
	}
	switch {
	case changed == 0 && len(problems) == 0:
		_, _ = fmt.Fprintf(e.stderr, "nothing to convert: no document of a previous version in %d files\n", len(files))
	case changed > 0 && !write:
		_, _ = fmt.Fprintf(e.stderr, "%d of %d files to convert: run the same command with --write to change them\n", changed, len(files))
	}
	if len(problems) > 0 {
		return migrateProblems(e, problems)
	}
	return nil
}

func printMigrateWarnings(e *env, m *config.Migration) {
	for _, w := range m.Warnings {
		_, _ = fmt.Fprintf(e.stderr, "warning: %s\n", w)
	}
}

// migrateProblems reports what could not be converted.
func migrateProblems(e *env, err error) error {
	diags, ok := errors.AsType[config.Diagnostics](err)
	if !ok {
		return &exitError{code: exitFailure, err: err}
	}
	files := map[string]bool{}
	for _, d := range diags {
		files[d.Pos.File] = true
		_, _ = fmt.Fprintln(e.stderr, d)
	}
	_, _ = fmt.Fprintf(e.stderr, "%s not converted: change what is reported above, then run the command again\n", plural(len(files), "file"))
	return &exitError{code: exitInvalidConfig, silent: true, err: diags}
}
