package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"reflect"

	"github.com/delivery-station/ds/pkg/types"
	"gopkg.in/yaml.v3"
)

func testDisplayConfig(timeout time.Duration) *types.Config {
	return &types.Config{
		Registry: types.RegistryConfig{Default: "ghcr.io/example"},
		Auth: types.AuthConfig{Credentials: []types.Credential{
			{Registry: "ghcr.io", Username: "user", Token: "tok-secret", Password: "pw-secret"},
			{Registry: "docker.io", Username: "anon"},
		}},
		Cache:   types.CacheConfig{Dir: "/tmp/cache", MaxSize: 1024, TTL: 7 * 24 * time.Hour},
		Plugins: types.PluginsConfig{Dir: "/tmp/plugins", AutoInstall: true, Timeout: &timeout},
		Settings: map[string]map[string]interface{}{
			"porter": {"id": int64(9007199254740993)},
		},
	}
}

func TestRenderConfigYAMLShowsReadableDurations(t *testing.T) {
	out, err := renderConfig(testDisplayConfig(90*time.Minute), "yaml", false)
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
	out, err := renderConfig(testDisplayConfig(0), "json", false)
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
	if _, err := renderConfig(testDisplayConfig(time.Minute), "toml", false); err == nil {
		t.Fatal("expected an error for an unsupported format")
	}
}

func TestRenderConfigJSONKeepsFieldsOrderAndPrecision(t *testing.T) {
	out, err := renderConfig(testDisplayConfig(time.Minute), "json", false)
	if err != nil {
		t.Fatalf("renderConfig failed: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "9007199254740993") {
		t.Errorf("large setting value lost precision:\n%s", text)
	}
	order := []string{`"Registry"`, `"Auth"`, `"Cache"`, `"Logging"`, `"Proxy"`, `"Plugins"`, `"Settings"`}
	for i := 1; i < len(order); i++ {
		if strings.Index(text, order[i-1]) > strings.Index(text, order[i]) {
			t.Errorf("expected %s before %s:\n%s", order[i-1], order[i], text)
		}
	}
	for _, field := range []string{`"MaxSize": 1024`, `"AutoInstall": true`, `"Timeout": "1m"`} {
		if !strings.Contains(text, field) {
			t.Errorf("expected %s in output:\n%s", field, text)
		}
	}
	if strings.Count(text, `"TTL"`) != 1 || strings.Count(text, `"Timeout"`) != 1 {
		t.Errorf("expected exactly one TTL and one Timeout key:\n%s", text)
	}
}

// jsonConfigView must list every top-level field of types.Config, in order,
// or `ds config show -f json` silently drops new configuration sections.
func TestJSONConfigViewMatchesConfig(t *testing.T) {
	cfgType, viewType := reflect.TypeOf(types.Config{}), reflect.TypeOf(jsonConfigView{})
	if cfgType.NumField() != viewType.NumField() {
		t.Fatalf("types.Config has %d fields, jsonConfigView %d", cfgType.NumField(), viewType.NumField())
	}
	for i := 0; i < cfgType.NumField(); i++ {
		if cfgType.Field(i).Name != viewType.Field(i).Name {
			t.Errorf("field %d: types.Config has %s, jsonConfigView %s", i, cfgType.Field(i).Name, viewType.Field(i).Name)
		}
	}
}

func TestRenderConfigRedactsSecrets(t *testing.T) {
	cfg := testDisplayConfig(time.Minute)
	for _, format := range []string{"yaml", "json"} {
		out, err := renderConfig(cfg, format, false)
		if err != nil {
			t.Fatalf("renderConfig(%s) failed: %v", format, err)
		}
		text := string(out)
		if strings.Contains(text, "tok-secret") || strings.Contains(text, "pw-secret") {
			t.Errorf("%s output shows secrets:\n%s", format, text)
		}
		if strings.Count(text, redactedValue) != 2 {
			t.Errorf("%s output: expected the token and password redacted, not the empty ones:\n%s", format, text)
		}

		out, err = renderConfig(cfg, format, true)
		if err != nil {
			t.Fatalf("renderConfig(%s) failed: %v", format, err)
		}
		if !strings.Contains(string(out), "tok-secret") || !strings.Contains(string(out), "pw-secret") {
			t.Errorf("%s output with showSecrets hides secrets:\n%s", format, out)
		}
	}
	if cfg.Auth.Credentials[0].Token != "tok-secret" {
		t.Error("redaction changed the caller's configuration")
	}
}
