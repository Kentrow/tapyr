package main

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kentrow/tapyr/internal/config"
	"github.com/kentrow/tapyr/internal/provider"
)

func newProviderListCmd(e *env, flags *globalFlags) *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List built-in and user provider packages",
		Long: "List the built-in provider packages and, when a configuration is given,\n" +
			"the packages of its providerPaths, in precedence order. --output json\n" +
			"adds the catalog metadata, the templates and the limits of every package,\n" +
			"and the catalog categories (the input of the provider catalog).",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if format != "table" && format != "json" {
				return &exitError{code: exitFailure, err: fmt.Errorf("invalid --output %q (want table or json)", format)}
			}
			listed, err := listPackages(e, flags)
			if err != nil {
				return err
			}
			if format == "json" {
				return printCatalogJSON(e, listed)
			}
			w := tabwriter.NewWriter(e.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tVERSION\tTEMPLATES\tVALIDATION\tSIMULATOR\tSTATUS\tORIGIN")
			for _, l := range listed {
				status := "active"
				if l.overridden {
					status = "overridden"
				}
				sim := "no"
				if l.pkg.Simulation != nil {
					sim = "yes"
				}

				validation := formatValidation(l.pkg.Provider.Metadata.Validation)

				fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n", l.pkg.Provider.Metadata.Name, l.pkg.Provider.Metadata.Version,
					len(l.pkg.JobTemplates), validation, sim, status, l.pkg.Origin)
			}
			if err := w.Flush(); err != nil {
				return err
			}
			fmt.Fprintln(e.stdout, "\nDetails of a package: tapyr provider show <name>")
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "output", "table", "output format: table or json")
	addProviderPathFlag(cmd, flags)
	return cmd
}

// listPackages returns the provider packages a command can show, in
// precedence order: those of the providerPaths of the configuration, then
// of --provider-path, then the built-in ones.
func listPackages(e *env, flags *globalFlags) ([]listedPackage, error) {
	loader, builtin, err := newLoader()
	if err != nil {
		return nil, err
	}
	var pkgs []*config.Package
	if paths := configPaths(e, flags); len(paths) > 0 {
		if pkgs, err = userPackages(loader, paths); err != nil {
			return nil, err
		}
	}
	for _, dir := range flags.providerPaths {
		found, err := provider.FromPath(loader, dir)
		if err != nil {
			return nil, &exitError{code: exitInvalidConfig, err: err}
		}
		pkgs = append(pkgs, found...)
	}
	listed := make([]listedPackage, 0, len(pkgs)+len(builtin))
	seen := map[config.Name]bool{}
	for i, p := range append(pkgs, builtin...) {
		name := p.Provider.Metadata.Name
		listed = append(listed, listedPackage{pkg: p, builtin: i >= len(pkgs), overridden: seen[name]})
		seen[name] = true
	}
	return listed, nil
}

// userPackages loads the packages of the providerPaths of a configuration.
func userPackages(loader *config.Loader, paths []string) ([]*config.Package, error) {
	cfg, err := loader.Parse(paths)
	if err != nil {
		return nil, &exitError{code: exitInvalidConfig, err: err}
	}
	if cfg.Settings == nil {
		return nil, nil
	}
	var pkgs []*config.Package
	for _, dir := range cfg.Settings.Spec.ProviderPaths {
		found, err := provider.FromPath(loader, dir)
		if err != nil {
			return nil, &exitError{code: exitInvalidConfig, err: err}
		}
		pkgs = append(pkgs, found...)
	}
	return pkgs, nil
}

// formatValidation returns the validation label for the provider list table.
// Real platform validation includes the date as declared, when present.
func formatValidation(v *config.Validation) string {
	switch {
	case v == nil:
		return "-"
	case v.Status == "real-platform":
		if v.Date != "" {
			return "real platform (" + v.Date + ")"
		}
		return "real platform"
	case v.Status == "simulator":
		return "simulator"
	}
	return "-"
}
