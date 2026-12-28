package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/kfriede/uictl/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.AddCommand(configCmd)
}

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "View and manage configuration",
	Long: `View and manage uictl configuration.

Examples:
  uictl config show                 Show current configuration
  uictl config path                 Show config file path
  uictl config set host 10.0.0.1   Set a config value
  uictl config profiles             List saved profiles`,
}

func init() {
	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configPathCmd)
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configProfilesCmd)
}

var configProfilesCmd = &cobra.Command{
	Use:   "profiles",
	Short: "List saved profiles (no secrets)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		list, err := config.ListProfiles()
		if err != nil {
			return err
		}
		if list == nil {
			list = []config.ProfileInfo{}
		}
		return printer.PrintResult(list)
	},
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show current configuration",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		display := map[string]any{
			"host":         cfg.Host,
			"hostSource":   cfg.Source("host"),
			"site":         cfg.Site,
			"siteSource":   cfg.Source("site"),
			"profile":      cfg.Profile,
			"insecure":     cfg.Insecure,
			"verbose":      cfg.Verbose,
			"debug":        cfg.Debug,
			"apiKeySource": cfg.APIKeySource(),
			"precedence":   config.PrecedenceDoc,
		}
		if cfg.CAFile != "" {
			display["caFile"] = cfg.CAFile
		}
		// The key itself is never printed, not even a suffix.
		if cfg.APIKeySource() == config.SourceNone {
			display["apiKey"] = "(not set)"
		} else {
			display["apiKey"] = "(set)"
		}

		return printer.PrintResult(display)
	},
}

var configPathCmd = &cobra.Command{
	Use:   "path",
	Short: "Show config directory path",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		_, _ = fmt.Fprintln(os.Stdout, config.Dir())
		return nil
	},
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a configuration value",
	Long: `Set a configuration value.

Supported keys: host, site, insecure

Examples:
  uictl config set host 192.168.1.1
  uictl config set site default
  uictl config set insecure true`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		key := strings.ToLower(args[0])
		value := args[1]

		switch key {
		case "host":
			cfg.Host = value
		case "site":
			cfg.Site = value
		case "insecure":
			cfg.Insecure = value == "true" || value == "1" || value == "yes"
		default:
			return fmt.Errorf("unknown config key: %s (supported: host, site, insecure)", key)
		}

		if err := config.Save(cfg); err != nil {
			return fmt.Errorf("saving config: %w", err)
		}

		printer.Success(fmt.Sprintf("Set %s = %s", key, value))
		return nil
	},
}
