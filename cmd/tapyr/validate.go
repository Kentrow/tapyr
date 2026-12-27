package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kentrow/tapyr/internal/auth"
	"github.com/kentrow/tapyr/internal/auth/plugins"
	"github.com/kentrow/tapyr/internal/clock"
	"github.com/kentrow/tapyr/internal/config"
	"github.com/kentrow/tapyr/internal/provider"
	"github.com/kentrow/tapyr/internal/runtime"
)

func newValidateCmd(e *env, flags *globalFlags) *cobra.Command {
	var checkSecrets bool
	var format string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate the configuration",
		Long: "Load the configuration, validate every document against its JSON Schema,\n" +
			"check references and semantic rules, and report every error as\n" +
			"file:line:column. Exit code 2 when the configuration is invalid.\n" +
			"--output json prints the result as one JSON object instead of text.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if format != "text" && format != "json" {
				return &exitError{code: exitFailure, err: fmt.Errorf("invalid --output %q (want text or json)", format)}
			}
			if format == "json" {
				return runValidateJSON(e, flags, checkSecrets)
			}
			cfg, err := loadConfig(e, flags)
			if err != nil {
				return err
			}
			tokens, err := offlineAuth(e.clock)
			if err != nil {
				return &exitError{code: exitFailure, err: err}
			}
			graph, err := compileGraph(e, cfg, runtime.Options{Auth: tokens})
			if err != nil {
				return err
			}
			warnNotCollected(e, graph)
			warnNoOutput(e, cfg)
			if checkSecrets {
				diags := config.CheckSecrets(cfg, config.SecretSource{LookupEnv: e.lookupEnv, ReadFile: os.ReadFile})
				if len(diags) > 0 {
					return invalidConfig(e, diags)
				}
			}
			_, err = fmt.Fprintf(e.stdout, "configuration is valid: %s\n", summary(cfg))
			return err
		},
	}
	cmd.Flags().BoolVar(&checkSecrets, "check-secrets", false,
		"also check that every referenced secret (environment variable or file) is set and not empty")
	cmd.Flags().StringVar(&format, "output", "text", "output format: text or json")
	addProviderPathFlag(cmd, flags)
	return cmd
}

// configPaths returns the --config flags, else TAPYR_CONFIG split with the
// OS path list separator.
func configPaths(e *env, flags *globalFlags) []string {
	if len(flags.configPaths) > 0 {
		return flags.configPaths
	}
	if v := e.getenv("TAPYR_CONFIG"); v != "" {
		return filepath.SplitList(v)
	}
	return nil
}

// splitLoadError separates a loadConfigParts error into the diagnostics
// to report when the configuration itself is invalid, or the exitError
// to return otherwise. An exitError is checked first because errors.As
// unwraps through it: a loader failure wraps diagnostics (a broken
// built-in package), and without this order it would be reported as a
// configuration error (exit code 2) instead of an internal error (1).
func splitLoadError(err error) (config.Diagnostics, *exitError) {
	if ee, ok := errors.AsType[*exitError](err); ok {
		return nil, ee
	}
	if diags, ok := errors.AsType[config.Diagnostics](err); ok {
		return diags, nil
	}
	return nil, &exitError{code: exitInvalidConfig, err: err}
}

// loadConfig loads and validates the configuration. Diagnostics are printed
// to stderr and turned into exit code 2.
func loadConfig(e *env, flags *globalFlags) (*config.Config, error) {
	cfg, warnings, err := loadConfigParts(e, flags)
	if err != nil {
		diags, exitErr := splitLoadError(err)
		if diags != nil {
			return nil, invalidConfig(e, diags)
		}
		return nil, exitErr
	}
	for _, w := range warnings {
		fmt.Fprintf(e.stderr, "warning: %s\n", warningText(w))
	}
	return cfg, nil
}

// warningText formats a warning for the text output: the diagnostic as
// file:line:column: path: message, or the bare message when the warning
// has no location.
func warningText(d config.Diagnostic) string {
	if d.Pos.File == "" && d.Path == "" {
		return d.Message
	}
	return d.String()
}

// loadConfigParts loads and validates the configuration without reporting
// anything: the caller decides how to present the warnings and the error.
// The error is config.Diagnostics for validation errors, an exitError
// carrying its own exit code (a loader failure is an internal error,
// exit code 1), or a plain error for other load failures (exit code 2).
func loadConfigParts(e *env, flags *globalFlags) (*config.Config, config.Diagnostics, error) {
	paths := configPaths(e, flags)
	if len(paths) == 0 {
		return nil, nil, &exitError{code: exitFailure, err: errors.New("no configuration path given (use --config or TAPYR_CONFIG)")}
	}
	loader, builtin, err := newLoader()
	if err != nil {
		return nil, nil, &exitError{code: exitFailure, err: err}
	}
	var extra []*config.Package
	for _, dir := range flags.providerPaths {
		found, err := provider.FromPath(loader, dir)
		if err != nil {
			return nil, nil, &exitError{code: exitInvalidConfig, err: err}
		}
		extra = append(extra, found...)
	}
	cfg, err := provider.LoadConfig(loader, paths, append(extra, builtin...))
	if err != nil {
		return nil, nil, err
	}
	warnings := append(config.Diagnostics{}, cfg.Warnings...)
	if msg := emptyWarning(cfg, paths); msg != "" {
		warnings = append(warnings, config.Diagnostic{Message: msg})
	}
	return cfg, warnings, nil
}

// emptyWarning returns the warning for a configuration whose paths hold no
// document of the user (an empty directory, a typo in the path, files of
// another extension): the configuration is valid, and collects nothing.
func emptyWarning(cfg *config.Config, paths []string) string {
	if len(cfg.Accounts)+len(cfg.Jobs)+len(cfg.Outputs) > 0 || cfg.Settings != nil && cfg.Settings.Source != nil {
		return ""
	}
	return fmt.Sprintf("no configuration document found in %s (files must end in .yaml or .yml; hidden files are skipped)",
		strings.Join(paths, ", "))
}

// compileGraph compiles the configuration into the runtime graph.
// Compilation errors are printed to stderr and turned into exit code 2.
func compileGraph(e *env, cfg *config.Config, opts runtime.Options) (*runtime.Graph, error) {
	graph, err := runtime.Compile(cfg, opts)
	if err != nil {
		if diags, ok := errors.AsType[config.Diagnostics](err); ok {
			return nil, invalidConfig(e, diags)
		}
		return nil, &exitError{code: exitFailure, err: err}
	}
	return graph, nil
}

// notCollectedWarnings returns one warning per job that is not collected
// (ADR 0013): a processing rule broader than intended shows at once.
func notCollectedWarnings(graph *runtime.Graph) []string {
	var out []string
	for _, j := range graph.NotCollectedJobs() {
		out = append(out, fmt.Sprintf("job %q (account %s) is not collected: %s (settings.collection.skipUnconsumed)",
			j.Name, j.Account, j.NotCollected))
	}
	return out
}

// warnNotCollected prints a warning for every job that is not collected
// (ADR 0013): a processing rule broader than intended shows at once.
func warnNotCollected(e *env, graph *runtime.Graph) {
	for _, w := range notCollectedWarnings(graph) {
		fmt.Fprintf(e.stderr, "warning: %s\n", w)
	}
}

// newLoader returns the configuration loader and the built-in packages.
func newLoader() (*config.Loader, []*config.Package, error) {
	loader, err := config.NewLoader()
	if err != nil {
		return nil, nil, &exitError{code: exitFailure, err: fmt.Errorf("initializing the configuration loader: %w", err)}
	}
	builtin, err := provider.Builtin(loader)
	if err != nil {
		return nil, nil, &exitError{code: exitFailure, err: fmt.Errorf("loading built-in provider packages: %w", err)}
	}
	return loader, builtin, nil
}

func invalidConfig(e *env, diags config.Diagnostics) error {
	for _, d := range diags {
		fmt.Fprintln(e.stderr, d)
	}
	noun := "errors"
	if len(diags) == 1 {
		noun = "error"
	}
	fmt.Fprintf(e.stderr, "configuration is invalid: %d %s\n", len(diags), noun)
	return &exitError{code: exitInvalidConfig, silent: true, err: diags}
}

// summary counts what the configuration of the user declares first, then
// the provider packages it can draw on (built in, or from provider paths).
func summary(cfg *config.Config) string {
	return fmt.Sprintf("%s, %s, %s (%s and %s available)",
		plural(len(cfg.Accounts), "account"), plural(len(cfg.Jobs), "job"), plural(len(cfg.Outputs), "output"),
		plural(len(cfg.Providers), "provider package"), plural(len(cfg.JobTemplates), "job template"))
}

// noOutputWarning returns the warning for a configuration that collects
// but declares no output: the jobs run and spend quota, and their metrics
// go nowhere. The warning gives the smallest output to copy.
func noOutputWarning(cfg *config.Config) string {
	if len(cfg.Outputs) > 0 || len(cfg.Jobs) == 0 {
		return ""
	}
	return `no Output document: the jobs run and spend quota, but their metrics go nowhere (/metrics answers 404). Add one, for example:

  apiVersion: ` + config.APIVersion + `
  kind: Output
  metadata: { name: prometheus }
  spec: { type: prometheus }`
}

// warnNoOutput warns about a configuration that collects but declares no
// output: the jobs run and spend quota, and their metrics go nowhere. The
// warning gives the smallest output to copy.
func warnNoOutput(e *env, cfg *config.Config) {
	if msg := noOutputWarning(cfg); msg != "" {
		fmt.Fprintf(e.stderr, "warning: %s\n\n", msg)
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// offlineAuth is the token manager of the commands that compile a
// configuration without running it (validate, plan, provider lint): it
// knows the auth plugins, to validate their configuration, and never
// requests a token.
func offlineAuth(clk clock.Clock) (*auth.Manager, error) {
	return auth.NewManager(auth.ManagerOptions{Clock: clk, Plugins: plugins.Builtin()})
}

// validateDiagnosticJSON is one error or warning of the JSON output of
// validate. File, line, column and path are left out when unknown.
type validateDiagnosticJSON struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

// validateJSON is the single object printed on stdout by
// validate --output json, whatever the result: errors and warnings are
// part of the object, and nothing else is printed.
type validateJSON struct {
	Valid    bool                     `json:"valid"`
	Errors   []validateDiagnosticJSON `json:"errors"`
	Warnings []validateDiagnosticJSON `json:"warnings"`
	// Summary counts what the configuration declares, as in the text
	// output ("1 account, 3 jobs, 1 output (...)"); present when valid.
	Summary string `json:"summary,omitempty"`
}

// runValidateJSON validates the configuration and prints the result as
// one JSON object on stdout. The exit code is the same as in text mode:
// 0 when valid, 2 when invalid, 1 for usage errors and internal errors.
func runValidateJSON(e *env, flags *globalFlags, checkSecrets bool) error {
	rep := validateJSON{Valid: true, Errors: []validateDiagnosticJSON{}, Warnings: []validateDiagnosticJSON{}}
	// fail prints the object collected so far and returns the exit error
	// for code; the error itself is not printed again.
	fail := func(code int, err error) error {
		if encErr := printValidateJSON(e, rep); encErr != nil {
			return encErr
		}
		return &exitError{code: code, silent: true, err: err}
	}
	// failWith reports err as one error entry, then fails with code.
	// Diagnostics keep their file, line, column and path; other errors
	// carry only their message. An exitError keeps its own code (see
	// splitLoadError): it is checked first because errors.As unwraps
	// through it to diagnostics a loader failure wraps.
	failWith := func(code int, err error) error {
		if ee, ok := errors.AsType[*exitError](err); ok {
			rep.Valid = false
			rep.Errors = append(rep.Errors, validateDiagnosticJSON{Message: ee.err.Error()})
			return fail(ee.code, ee.err)
		}
		if diags, ok := errors.AsType[config.Diagnostics](err); ok {
			rep.Valid = false
			rep.Errors = append(rep.Errors, diagnosticsJSON(diags)...)
			return fail(code, diags)
		}
		rep.Valid = false
		rep.Errors = append(rep.Errors, validateDiagnosticJSON{Message: err.Error()})
		return fail(code, err)
	}

	cfg, warnings, err := loadConfigParts(e, flags)
	rep.Warnings = append(rep.Warnings, diagnosticsJSON(warnings)...)
	if err != nil {
		return failWith(exitInvalidConfig, err)
	}
	tokens, err := offlineAuth(e.clock)
	if err != nil {
		return failWith(exitFailure, err)
	}
	graph, err := runtime.Compile(cfg, runtime.Options{Auth: tokens})
	if err != nil {
		// Compilation errors are exit code 2 for diagnostics, 1 otherwise,
		// as in text mode.
		if _, ok := errors.AsType[config.Diagnostics](err); ok {
			return failWith(exitInvalidConfig, err)
		}
		return failWith(exitFailure, err)
	}
	for _, w := range notCollectedWarnings(graph) {
		rep.Warnings = append(rep.Warnings, validateDiagnosticJSON{Message: w})
	}
	if msg := noOutputWarning(cfg); msg != "" {
		rep.Warnings = append(rep.Warnings, validateDiagnosticJSON{Message: msg})
	}
	if checkSecrets {
		diags := config.CheckSecrets(cfg, config.SecretSource{LookupEnv: e.lookupEnv, ReadFile: os.ReadFile})
		if len(diags) > 0 {
			rep.Valid = false
			rep.Errors = append(rep.Errors, diagnosticsJSON(diags)...)
			return fail(exitInvalidConfig, diags)
		}
	}
	rep.Summary = summary(cfg)
	return printValidateJSON(e, rep)
}

// diagnosticsJSON converts diagnostics to their JSON form.
func diagnosticsJSON(diags config.Diagnostics) []validateDiagnosticJSON {
	out := make([]validateDiagnosticJSON, 0, len(diags))
	for _, d := range diags {
		out = append(out, validateDiagnosticJSON{
			File: d.Pos.File, Line: d.Pos.Line, Column: d.Pos.Column, Path: d.Path, Message: d.Message,
		})
	}
	return out
}

func printValidateJSON(e *env, rep validateJSON) error {
	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}
