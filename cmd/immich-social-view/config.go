package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"immich-social-view/internal/config"
)

// addConfigFlags registers --config and one flag per config.Field.
func addConfigFlags(fs *pflag.FlagSet, path *string) {
	fs.StringVar(path, "config", "", "TOML config file (default: $"+config.EnvAppDir+"/"+config.DefaultFileName+" if present)")
	for _, f := range config.Fields {
		usage := f.Usage + " (env " + f.Env + ", key " + f.Key + ")"
		if f.Bool {
			fs.Bool(f.Flag, false, usage)
		} else {
			fs.String(f.Flag, "", usage)
		}
	}
}

// loadConfig applies flags that were explicitly set on top of env/file.
func loadConfig(fs *pflag.FlagSet, path string) (*config.Config, error) {
	flags := map[string]string{}
	for _, f := range config.Fields {
		if fl := fs.Lookup(f.Flag); fl != nil && fl.Changed {
			flags[f.Flag] = fl.Value.String()
		}
	}
	return config.Load(config.Options{ConfigPath: path, Flags: flags})
}

func configCmd() *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Inspect the configuration"}
	var path string
	var asJSON bool
	validate := &cobra.Command{
		Use:   "validate",
		Short: "Check the configuration (same rules as serve) and exit non-zero on errors",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(cmd.Flags(), path)
			if asJSON {
				out := map[string]any{"valid": err == nil}
				if err != nil {
					out["error"] = err.Error()
				}
				if cfg != nil {
					out["file"] = cfg.File
				}
				printJSON(cmd.OutOrStdout(), out)
				if err != nil {
					cmd.SilenceErrors = true
				}
			}
			return err
		},
	}
	addConfigFlags(validate.Flags(), &path)
	validate.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	c.AddCommand(validate)
	return c
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode JSON: %w", err)
	}
	return nil
}
