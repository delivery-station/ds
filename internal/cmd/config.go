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
	configShowSecrets  bool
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
(defaults, config file, environment variables, and CLI flags).
Credential tokens and passwords are hidden unless --show-secrets is given.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		loader := config.NewLoader()
		cfg, err := loader.Load()
		if err != nil {
			return fmt.Errorf("failed to load configuration: %w", err)
		}

		output, err := renderConfig(cfg, configOutputFormat, configShowSecrets)
		if err != nil {
			return err
		}

		fmt.Println(string(output))
		return nil
	},
}

// redactedValue replaces credential secrets in `ds config show` unless --show-secrets is given
const redactedValue = "REDACTED"

// renderConfig formats cfg for display. Durations are shown as "5m" or "7d"
// rather than in nanoseconds, so they read back as configuration values.
// Credential tokens and passwords are replaced unless showSecrets is set.
// types.Config itself keeps its encoding: plugins decode it from the host's JSON payload.
func renderConfig(cfg *types.Config, format string, showSecrets bool) ([]byte, error) {
	if !showSecrets {
		cfg = redactSecrets(cfg)
	}

	var output []byte
	var err error
	switch format {
	case "json":
		output, err = json.MarshalIndent(newJSONConfigView(cfg), "", "  ")
	case "yaml":
		output, err = renderConfigYAML(cfg)
	default:
		return nil, fmt.Errorf("unsupported output format: %s (use json or yaml)", format)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to format configuration: %w", err)
	}
	return output, nil
}

// redactSecrets returns a copy of cfg with credential tokens and passwords replaced.
func redactSecrets(cfg *types.Config) *types.Config {
	redacted := *cfg
	redacted.Auth.Credentials = make([]types.Credential, len(cfg.Auth.Credentials))
	for i, cred := range cfg.Auth.Credentials {
		if cred.Token != "" {
			cred.Token = redactedValue
		}
		if cred.Password != "" {
			cred.Password = redactedValue
		}
		redacted.Auth.Credentials[i] = cred
	}
	if cfg.Auth.Credentials == nil {
		redacted.Auth.Credentials = nil
	}
	return &redacted
}

// jsonConfigView is types.Config as `ds config show -f json` prints it: the same
// fields in the same order, with durations as strings. The embedded structs keep
// every other field; the outer TTL and Timeout fields hide the embedded ones.
type jsonConfigView struct {
	Registry types.RegistryConfig
	Auth     types.AuthConfig
	Cache    jsonCacheView
	Logging  types.LoggingConfig
	Proxy    types.ProxyConfig
	Plugins  jsonPluginsView
	Settings map[string]map[string]interface{}
}

type jsonCacheView struct {
	types.CacheConfig
	TTL string
}

type jsonPluginsView struct {
	types.PluginsConfig
	Timeout *string
}

func newJSONConfigView(cfg *types.Config) jsonConfigView {
	view := jsonConfigView{
		Registry: cfg.Registry,
		Auth:     cfg.Auth,
		Cache:    jsonCacheView{CacheConfig: cfg.Cache, TTL: config.FormatDuration(cfg.Cache.TTL)},
		Logging:  cfg.Logging,
		Proxy:    cfg.Proxy,
		Plugins:  jsonPluginsView{PluginsConfig: cfg.Plugins},
		Settings: cfg.Settings,
	}
	if cfg.Plugins.Timeout != nil {
		timeout := config.FormatDuration(*cfg.Plugins.Timeout)
		view.Plugins.Timeout = &timeout
	}
	return view
}

// renderConfigYAML encodes cfg as YAML, then rewrites the duration values in place
// so the key order stays that of the struct.
func renderConfigYAML(cfg *types.Config) ([]byte, error) {
	var doc yaml.Node
	if err := doc.Encode(cfg); err != nil {
		return nil, err
	}
	durations := []struct {
		path  []string
		value *time.Duration
	}{
		{[]string{"cache", "ttl"}, &cfg.Cache.TTL},
		{[]string{"plugins", "timeout"}, cfg.Plugins.Timeout},
	}
	for _, d := range durations {
		if node := yamlLookup(&doc, d.path...); node != nil && d.value != nil {
			node.SetString(config.FormatDuration(*d.value))
			node.Style = yaml.DoubleQuotedStyle
		}
	}
	return yaml.Marshal(&doc)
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
	configShowCmd.Flags().BoolVar(&configShowSecrets, "show-secrets", false, "Show credential tokens and passwords instead of "+redactedValue)
}
