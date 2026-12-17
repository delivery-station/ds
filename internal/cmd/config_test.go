package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/delivery-station/ds/pkg/types"
	"gopkg.in/yaml.v3"
)

func testDisplayConfig(timeout time.Duration) *types.Config {
	return &types.Config{
		Cache:   types.CacheConfig{Dir: "/tmp/cache", TTL: 7 * 24 * time.Hour},
		Plugins: types.PluginsConfig{Dir: "/tmp/plugins", Timeout: &timeout},
	}
}

func TestRenderConfigYAMLShowsReadableDurations(t *testing.T) {
	out, err := renderConfig(testDisplayConfig(90*time.Minute), "yaml")
	if err != nil {
		t.Fatalf("renderConfig failed: %v", err)
	}
	var doc struct {
		Cache struct {
			TTL string `yaml:"ttl"`
		} `yaml:"cache"`
		Plugins struct {
			Timeout string `yaml:"timeout"`
		} `yaml:"plugins"`
	}
	if err := yaml.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output is not YAML: %v\n%s", err, out)
	}
	if doc.Cache.TTL != "7d" || doc.Plugins.Timeout != "1h30m" {
		t.Errorf("expected ttl 7d and timeout 1h30m, got %q and %q\n%s", doc.Cache.TTL, doc.Plugins.Timeout, out)
	}
	// Key order follows the struct, not the alphabet
	if strings.Index(string(out), "registry:") > strings.Index(string(out), "cache:") {
		t.Errorf("expected registry before cache:\n%s", out)
	}
}

func TestRenderConfigJSONShowsReadableDurations(t *testing.T) {
	out, err := renderConfig(testDisplayConfig(0), "json")
	if err != nil {
		t.Fatalf("renderConfig failed: %v", err)
	}
	var doc struct {
		Cache   struct{ TTL string }
		Plugins struct{ Timeout string }
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if doc.Cache.TTL != "7d" || doc.Plugins.Timeout != "0s" {
		t.Errorf("expected ttl 7d and timeout 0s, got %q and %q", doc.Cache.TTL, doc.Plugins.Timeout)
	}
}

func TestRenderConfigUnsupportedFormat(t *testing.T) {
	if _, err := renderConfig(testDisplayConfig(time.Minute), "toml"); err == nil {
		t.Fatal("expected an error for an unsupported format")
	}
}
