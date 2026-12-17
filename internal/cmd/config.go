package cmd

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/delivery-station/ds/internal/config"
	"github.com/delivery-station/ds/pkg/types"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	configOutputFormat string
)

// configCmd represents the config command
var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Manage DS configuration",
	Long: `Manage DS configuration including viewing effective configuration,
validating config files, and displaying configuration sources.`,
}

// configShowCmd shows the effective configuration
var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Show effective configuration",
	Long: `Display the effective configuration after merging all sources
(defaults, config file, environment variables, and CLI flags).`,
	RunE: func(cmd *cobra.Command, args []string) error {
		loader := config.NewLoader()
		cfg, err := loader.Load()
		if err != nil {
			return fmt.Errorf("failed to load configuration: %w", err)
		}

		output, err := renderConfig(cfg, configOutputFormat)
		if err != nil {
			return err
		}

		fmt.Println(string(output))
		return nil
	},
}

// renderConfig formats cfg for display. Durations are shown as "5m" or "7d"
// rather than in nanoseconds, so the YAML output can be used as a config file.
// types.Config itself keeps its encoding: plugins decode it from the host's JSON payload.
func renderConfig(cfg *types.Config, format string) ([]byte, error) {
	durations := []struct {
		yamlPath, jsonPath [2]string
		value              *time.Duration
	}{
		{[2]string{"cache", "ttl"}, [2]string{"Cache", "TTL"}, &cfg.Cache.TTL},
		{[2]string{"plugins", "timeout"}, [2]string{"Plugins", "Timeout"}, cfg.Plugins.Timeout},
	}

	switch format {
	case "json":
		raw, err := json.Marshal(cfg)
		if err != nil {
			return nil, fmt.Errorf("failed to format configuration: %w", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, fmt.Errorf("failed to format configuration: %w", err)
		}
		for _, d := range durations {
			if section, ok := doc[d.jsonPath[0]].(map[string]any); ok && d.value != nil {
				section[d.jsonPath[1]] = config.FormatDuration(*d.value)
			}
		}
		output, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("failed to format configuration: %w", err)
		}
		return output, nil
	case "yaml":
		var doc yaml.Node
		if err := doc.Encode(cfg); err != nil {
			return nil, fmt.Errorf("failed to format configuration: %w", err)
		}
		for _, d := range durations {
			if node := yamlLookup(&doc, d.yamlPath[:]...); node != nil && d.value != nil {
				node.SetString(config.FormatDuration(*d.value))
				node.Style = yaml.DoubleQuotedStyle
			}
		}
		output, err := yaml.Marshal(&doc)
		if err != nil {
			return nil, fmt.Errorf("failed to format configuration: %w", err)
		}
		return output, nil
	default:
		return nil, fmt.Errorf("unsupported output format: %s (use json or yaml)", format)
	}
}

// yamlLookup returns the value node at the given mapping keys, or nil.
func yamlLookup(node *yaml.Node, keys ...string) *yaml.Node {
	if node.Kind == yaml.DocumentNode && len(node.Content) == 1 {
		node = node.Content[0]
	}
	for _, key := range keys {
		if node.Kind != yaml.MappingNode {
			return nil
		}
		var next *yaml.Node
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				next = node.Content[i+1]
				break
			}
		}
		if next == nil {
			return nil
		}
		node = next
	}
	return node
}

// configValidateCmd validates the configuration
var configValidateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate configuration",
	Long: `Validate the configuration file and report any errors.
Checks for syntax errors, missing required fields, and invalid values.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		loader := config.NewLoader()
		cfg, err := loader.Load()
		if err != nil {
			fmt.Println("❌ Configuration validation failed:")
			fmt.Printf("   %v\n", err)
			return err
		}

		fmt.Println("✅ Configuration is valid")
		fmt.Printf("   Registry: %s\n", cfg.Registry.Default)
		fmt.Printf("   Cache dir: %s\n", cfg.Cache.Dir)
		fmt.Printf("   Plugin dir: %s\n", cfg.Plugins.Dir)
		fmt.Printf("   Log level: %s\n", cfg.Logging.Level)

		return nil
	},
}

// configPathCmd shows the configuration file path
var configPathCmd = &cobra.Command{
	Use:   "path",
	Short: "Show configuration file path",
	Long:  `Display the path to the configuration file being used.`,
	Run: func(cmd *cobra.Command, args []string) {
		if cfgFile != "" {
			fmt.Printf("Configuration file: %s (explicitly set)\n", cfgFile)
		} else {
			defaultPath := config.GetConfigPath()
			fmt.Printf("Default configuration path: %s\n", defaultPath)
			fmt.Println("\nConfiguration search paths:")
			fmt.Println("  1. ./config.yaml (current directory)")
			fmt.Println("  2. " + defaultPath)
		}
	},
}

func init() {
	// Add config command to root
	rootCmd.AddCommand(configCmd)

	// Add subcommands
	configCmd.AddCommand(configShowCmd)
	configCmd.AddCommand(configValidateCmd)
	configCmd.AddCommand(configPathCmd)

	// Flags for show command
	configShowCmd.Flags().StringVarP(&configOutputFormat, "format", "f", "yaml", "Output format (yaml or json)")
}
