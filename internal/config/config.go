package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Value sources reported by `uictl config show` and `uictl config profiles`.
const (
	SourceFlag    = "flag"
	SourceProfile = "profile"
	SourceEnv     = "env"
	SourceConfig  = "config"
	SourceKeyring = "keyring"
	SourceCmd     = "api_key_cmd"
	SourceDefault = "default"
	SourceNone    = "none"
)

// PrecedenceDoc documents the resolution order.
const PrecedenceDoc = "flag > profile file (with --profile) > env UICTL_* > config.yaml > default; api key: profile api_key > api_key_cmd > env UICTL_API_KEY > keyring"

// Config holds all configuration for uictl.
type Config struct {
	Host      string   `mapstructure:"host"`
	Site      string   `mapstructure:"site"`
	Profile   string   `mapstructure:"profile"`
	APIKey    string   `mapstructure:"api_key"`
	APIKeyCmd []string `mapstructure:"api_key_cmd"`
	CAFile    string   `mapstructure:"ca_file"`
	Insecure  bool     `mapstructure:"insecure"`
	Verbose   bool     `mapstructure:"verbose"`
	Debug     bool     `mapstructure:"debug"`

	// Sources records where host, site, insecure, ca_file and api_key came from.
	Sources map[string]string `mapstructure:"-"`
}

// Default returns a Config with sensible defaults.
func Default() *Config {
	return &Config{
		Site:    "default",
		Sources: map[string]string{"site": SourceDefault},
	}
}

// Source returns where a setting came from, or "none".
func (c *Config) Source(key string) string {
	if s, ok := c.Sources[key]; ok {
		return s
	}
	return SourceNone
}

// ValidProfileName rejects names that could escape the config directory.
func ValidProfileName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("invalid profile name %q", name)
	}
	return nil
}

func readFile(v *viper.Viper) (bool, error) {
	if err := v.ReadInConfig(); err != nil {
		var nf viper.ConfigFileNotFoundError
		if errors.As(err, &nf) {
			return false, nil
		}
		return false, fmt.Errorf("reading config: %w", err)
	}
	return true, nil
}

// Load resolves configuration.
//
// Without a profile the order is: env > config.yaml > default (unchanged).
// With a profile the order is: profile file > env > default, so a profile
// can never be silently overridden by UICTL_* variables exported for another
// controller. A missing profile file is an error. Flags are applied by the
// caller and beat everything.
func Load(profile string) (*Config, error) {
	cfg := Default()
	cfg.Profile = profile

	v := viper.New()
	v.SetConfigType("yaml")
	fileSource := SourceConfig
	if profile != "" {
		if err := ValidProfileName(profile); err != nil {
			return cfg, err
		}
		v.SetConfigFile(filepath.Join(configDir(), profile+".yaml"))
		fileSource = SourceProfile
	} else {
		v.SetConfigName("config")
		v.AddConfigPath(configDir())
		v.AddConfigPath(".")
	}
	found, err := readFile(v)
	if err != nil {
		return cfg, err
	}
	if !found && profile != "" {
		// SetConfigFile yields a plain OS error for a missing file.
		return cfg, fmt.Errorf("profile %q not found in %s", profile, configDir())
	}

	fileFirst := profile != ""
	pick := func(key string) (string, string) {
		fv := ""
		if found {
			fv = v.GetString(key)
		}
		ev := os.Getenv("UICTL_" + strings.ToUpper(key))
		if fileFirst {
			if fv != "" {
				return fv, fileSource
			}
			if ev != "" {
				return ev, SourceEnv
			}
		} else {
			if ev != "" {
				return ev, SourceEnv
			}
			if fv != "" {
				return fv, fileSource
			}
		}
		return "", ""
	}

	if val, src := pick("host"); val != "" {
		cfg.Host, cfg.Sources["host"] = val, src
	}
	if val, src := pick("site"); val != "" {
		cfg.Site, cfg.Sources["site"] = val, src
	}
	if val, src := pick("insecure"); val != "" {
		cfg.Insecure = val == "true" || val == "1" || val == "yes"
		cfg.Sources["insecure"] = src
	}
	if found {
		if val := v.GetString("ca_file"); val != "" {
			cfg.CAFile, cfg.Sources["ca_file"] = val, fileSource
		}
		if cmdv := v.GetStringSlice("api_key_cmd"); len(cmdv) > 0 {
			cfg.APIKeyCmd = cmdv
		}
	}

	// API key. A profile that names its own host never inherits the env key:
	// that key belongs to whatever controller UICTL_HOST points at.
	envKey := os.Getenv("UICTL_API_KEY")
	fileKey := ""
	if found {
		fileKey = v.GetString("api_key")
	}
	switch {
	case fileFirst && fileKey != "":
		cfg.APIKey, cfg.Sources["api_key"] = fileKey, SourceProfile
	case fileFirst && len(cfg.APIKeyCmd) > 0:
		// resolved lazily by ResolveAPIKey
	case fileFirst && cfg.Sources["host"] == SourceProfile:
		// keyring only; never the env key
	case envKey != "":
		cfg.APIKey, cfg.Sources["api_key"] = envKey, SourceEnv
	case fileKey != "":
		cfg.APIKey, cfg.Sources["api_key"] = fileKey, fileSource
	}
	return cfg, nil
}

var (
	keyringGet = GetSecret
	cmdTimeout = 30 * time.Second
)

// ResolveAPIKey returns the API key and its source. Order: key already in
// config (profile/env/file) > api_key_cmd > OS keyring. The key is never
// logged and never appears in returned errors.
func (c *Config) ResolveAPIKey() (key, source string, err error) {
	if c.APIKey != "" {
		return c.APIKey, c.Source("api_key"), nil
	}
	if len(c.APIKeyCmd) > 0 {
		key, err = runKeyCmd(c.APIKeyCmd)
		if err != nil {
			return "", SourceCmd, err
		}
		return key, SourceCmd, nil
	}
	if secret, kerr := keyringGet(c.Profile); kerr == nil && secret != "" {
		return secret, SourceKeyring, nil
	}
	return "", SourceNone, nil
}

// APIKeySource reports where the key would come from without running
// api_key_cmd or reading the secret.
func (c *Config) APIKeySource() string {
	if c.APIKey != "" {
		return c.Source("api_key")
	}
	if len(c.APIKeyCmd) > 0 {
		return SourceCmd
	}
	if secret, err := keyringGet(c.Profile); err == nil && secret != "" {
		return SourceKeyring
	}
	return SourceNone
}

// runKeyCmd runs argv directly (no shell) and returns trimmed stdout.
// stderr is discarded and stdout is never echoed in errors.
func runKeyCmd(argv []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- user-configured command, no shell
	var out bytes.Buffer
	c.Stdout = &out
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("api_key_cmd %q timed out", filepath.Base(argv[0]))
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("api_key_cmd %q failed: exit status %d", filepath.Base(argv[0]), ee.ExitCode())
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("api_key_cmd %q timed out", filepath.Base(argv[0]))
		}
		return "", fmt.Errorf("api_key_cmd %q could not run", filepath.Base(argv[0]))
	}
	key := strings.TrimSpace(out.String())
	if key == "" {
		return "", fmt.Errorf("api_key_cmd %q returned no output", filepath.Base(argv[0]))
	}
	return key, nil
}

// ProfileInfo describes a saved profile without any secret.
type ProfileInfo struct {
	Name      string `json:"name"`
	Host      string `json:"host"`
	Site      string `json:"site"`
	APIKeySrc string `json:"apiKeySource"`
	CAFile    string `json:"caFile,omitempty"`
}

// ListProfiles lists *.yaml files in the config dir. config.yaml is the
// unnamed default profile and is reported as "(default)".
func ListProfiles() ([]ProfileInfo, error) {
	entries, err := os.ReadDir(configDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []ProfileInfo
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || filepath.Ext(n) != ".yaml" {
			continue
		}
		name := strings.TrimSuffix(n, ".yaml")
		prof := name
		display := name
		if name == "config" {
			prof, display = "", "(default)"
		}
		v := viper.New()
		v.SetConfigFile(filepath.Join(configDir(), n))
		v.SetConfigType("yaml")
		if err := v.ReadInConfig(); err != nil {
			continue
		}
		info := ProfileInfo{Name: display, Host: v.GetString("host"), Site: v.GetString("site"), CAFile: v.GetString("ca_file")}
		if info.Site == "" {
			info.Site = "default"
		}
		switch {
		case v.GetString("api_key") != "":
			info.APIKeySrc = SourceProfile
		case len(v.GetStringSlice("api_key_cmd")) > 0:
			info.APIKeySrc = SourceCmd
		default:
			if s, kerr := keyringGet(prof); kerr == nil && s != "" {
				info.APIKeySrc = SourceKeyring
			} else {
				info.APIKeySrc = SourceNone
			}
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Dir returns the XDG-compliant config directory for uictl.
func Dir() string {
	return configDir()
}

func configDir() string {
	if d := os.Getenv("UICTL_CONFIG"); d != "" {
		return d
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "uictl")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".uictl"
	}
	return filepath.Join(home, ".config", "uictl")
}

// EnsureDir creates the config directory if it doesn't exist.
func EnsureDir() error {
	dir := configDir()
	return os.MkdirAll(dir, 0700)
}

// Save writes the config to the config directory.
func Save(cfg *Config) error {
	if err := EnsureDir(); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}

	v := viper.New()
	v.Set("host", cfg.Host)
	v.Set("site", cfg.Site)
	v.Set("insecure", cfg.Insecure)
	// Preserve profile-only fields so `config set` does not silently drop them.
	if cfg.CAFile != "" {
		v.Set("ca_file", cfg.CAFile)
	}
	if len(cfg.APIKeyCmd) > 0 {
		v.Set("api_key_cmd", cfg.APIKeyCmd)
	}

	name := "config"
	if cfg.Profile != "" {
		name = cfg.Profile
	}

	configPath := filepath.Join(configDir(), name+".yaml")
	if err := v.WriteConfigAs(configPath); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}

	// Restrictive permissions — config may contain non-secret settings,
	// but we protect it anyway since API keys fall back here.
	return os.Chmod(configPath, 0600)
}
