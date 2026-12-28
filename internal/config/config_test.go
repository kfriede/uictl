package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeKey = "FAKE-KEY-do-not-leak-0123456789"

// setup isolates config dir and env and stubs the keyring.
func setup(t *testing.T, files map[string]string, env map[string]string, keyring string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("UICTL_CONFIG", dir)
	for _, k := range []string{"UICTL_HOST", "UICTL_SITE", "UICTL_API_KEY", "UICTL_INSECURE"} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := keyringGet
	keyringGet = func(string) (string, error) { return keyring, nil }
	t.Cleanup(func() { keyringGet = old })
}

func TestPrecedenceTable(t *testing.T) {
	prof := "host: 192.168.1.1\nsite: ns\n"
	cases := []struct {
		name    string
		profile string
		files   map[string]string
		env     map[string]string
		host    string
		hostSrc string
		site    string
		siteSrc string
	}{
		{"default only", "", nil, nil, "", "none", "default", SourceDefault},
		{"env only", "", nil, map[string]string{"UICTL_HOST": "unifi.local", "UICTL_SITE": "home"}, "unifi.local", SourceEnv, "home", SourceEnv},
		{"config file only", "", map[string]string{"config.yaml": "host: cfg.local\n"}, nil, "cfg.local", SourceConfig, "default", SourceDefault},
		{"no profile: env beats config (unchanged)", "", map[string]string{"config.yaml": "host: cfg.local\n"}, map[string]string{"UICTL_HOST": "unifi.local"}, "unifi.local", SourceEnv, "default", SourceDefault},
		// Regression: profile must beat env.
		{"profile beats env", "northstar", map[string]string{"northstar.yaml": prof}, map[string]string{"UICTL_HOST": "unifi.local", "UICTL_SITE": "home"}, "192.168.1.1", SourceProfile, "ns", SourceProfile},
		{"profile falls back to env for unset field", "northstar", map[string]string{"northstar.yaml": "host: 192.168.1.1\n"}, map[string]string{"UICTL_SITE": "home"}, "192.168.1.1", SourceProfile, "home", SourceEnv},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup(t, tc.files, tc.env, "")
			cfg, err := Load(tc.profile)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Host != tc.host || cfg.Source("host") != tc.hostSrc {
				t.Errorf("host = %q (%s), want %q (%s)", cfg.Host, cfg.Source("host"), tc.host, tc.hostSrc)
			}
			if cfg.Site != tc.site || cfg.Source("site") != tc.siteSrc {
				t.Errorf("site = %q (%s), want %q (%s)", cfg.Site, cfg.Source("site"), tc.site, tc.siteSrc)
			}
		})
	}
}

func TestProfileNeverInheritsEnvKeyWhenItHasItsOwnHost(t *testing.T) {
	setup(t, map[string]string{"northstar.yaml": "host: 192.168.1.1\n"}, map[string]string{"UICTL_API_KEY": "HOME-KEY"}, "")
	cfg, err := Load("northstar")
	if err != nil {
		t.Fatal(err)
	}
	key, src, _ := cfg.ResolveAPIKey()
	if key != "" || src != SourceNone {
		t.Fatalf("profile with own host inherited env key: %q %s", key, src)
	}
}

func TestProfileKeyOrder(t *testing.T) {
	// profile api_key beats env
	setup(t, map[string]string{"p.yaml": "host: h\napi_key: PROFILE-KEY\n"}, map[string]string{"UICTL_API_KEY": "ENV-KEY"}, "KR")
	cfg, _ := Load("p")
	if k, s, _ := cfg.ResolveAPIKey(); k != "PROFILE-KEY" || s != SourceProfile {
		t.Errorf("got %s", s)
	}
	// env key used without profile
	setup(t, nil, map[string]string{"UICTL_API_KEY": "ENV-KEY"}, "KR")
	cfg, _ = Load("")
	if k, s, _ := cfg.ResolveAPIKey(); k != "ENV-KEY" || s != SourceEnv {
		t.Errorf("got %s", s)
	}
	// keyring last
	setup(t, nil, nil, "KR")
	cfg, _ = Load("")
	if k, s, _ := cfg.ResolveAPIKey(); k != "KR" || s != SourceKeyring {
		t.Errorf("got %s", s)
	}
	// keyring for a profile with its own host
	setup(t, map[string]string{"p.yaml": "host: h\n"}, nil, "KR")
	cfg, _ = Load("p")
	if k, s, _ := cfg.ResolveAPIKey(); k != "KR" || s != SourceKeyring {
		t.Errorf("got %s", s)
	}
}

func TestMissingProfileIsAnError(t *testing.T) {
	setup(t, nil, map[string]string{"UICTL_HOST": "unifi.local"}, "")
	if _, err := Load("nope"); err == nil {
		t.Fatal("expected error for missing profile")
	}
	for _, bad := range []string{"../x", "a/b", ".."} {
		if _, err := Load(bad); err == nil {
			t.Errorf("expected error for %q", bad)
		}
	}
}

func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "keycmd.sh")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAPIKeyCmd(t *testing.T) {
	t.Run("success trims newline", func(t *testing.T) {
		c := &Config{APIKeyCmd: []string{script(t, "echo "+fakeKey)}}
		k, s, err := c.ResolveAPIKey()
		if err != nil || k != fakeKey || s != SourceCmd {
			t.Fatalf("%q %s %v", k, s, err)
		}
	})
	t.Run("no shell interpretation", func(t *testing.T) {
		c := &Config{APIKeyCmd: []string{"echo", "a;b $HOME"}}
		k, _, _ := c.ResolveAPIKey()
		if k != "a;b $HOME" {
			t.Fatalf("shell was used: %q", k)
		}
	})
	t.Run("non-zero exit hides output", func(t *testing.T) {
		c := &Config{APIKeyCmd: []string{script(t, "echo "+fakeKey+"; echo "+fakeKey+" >&2; exit 3")}}
		_, _, err := c.ResolveAPIKey()
		if err == nil || strings.Contains(err.Error(), fakeKey) || !strings.Contains(err.Error(), "exit status 3") {
			t.Fatalf("bad error: %v", err)
		}
	})
	t.Run("empty output", func(t *testing.T) {
		c := &Config{APIKeyCmd: []string{script(t, "printf '  \\n'")}}
		if _, _, err := c.ResolveAPIKey(); err == nil || !strings.Contains(err.Error(), "no output") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("missing binary", func(t *testing.T) {
		c := &Config{APIKeyCmd: []string{"/nonexistent/" + fakeKey}}
		_, _, err := c.ResolveAPIKey()
		if err == nil || strings.Contains(err.Error(), "/nonexistent") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		old := cmdTimeout
		cmdTimeout = 100 * time.Millisecond
		defer func() { cmdTimeout = old }()
		c := &Config{APIKeyCmd: []string{"sleep", "5"}}
		if _, _, err := c.ResolveAPIKey(); err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("profile wires it and never persists key", func(t *testing.T) {
		sc := script(t, "echo "+fakeKey)
		setup(t, map[string]string{"ns.yaml": "host: 192.168.1.1\napi_key_cmd: [\"" + sc + "\"]\nca_file: /tmp/ca.pem\n"}, map[string]string{"UICTL_API_KEY": "HOME-KEY"}, "")
		cfg, err := Load("ns")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.APIKeySource() != SourceCmd || cfg.CAFile != "/tmp/ca.pem" {
			t.Fatalf("src=%s ca=%s", cfg.APIKeySource(), cfg.CAFile)
		}
		if k, _, _ := cfg.ResolveAPIKey(); k != fakeKey {
			t.Fatal("cmd key not used over env")
		}
		if err := Save(cfg); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(Dir(), "ns.yaml"))
		if strings.Contains(string(b), fakeKey) || !strings.Contains(string(b), "api_key_cmd") || !strings.Contains(string(b), "ca_file") {
			t.Fatalf("saved file wrong: %s", b)
		}
	})
}

func TestListProfiles(t *testing.T) {
	setup(t, map[string]string{
		"config.yaml":    "host: home.local\n",
		"northstar.yaml": "host: 192.168.1.1\nsite: ns\napi_key_cmd: [op-sa, read, x]\nca_file: /etc/ca.pem\n",
		"plain.yaml":     "host: x\napi_key: " + fakeKey + "\n",
		"bare.yaml":      "host: y\n",
		"notes.txt":      "ignored",
	}, nil, "")
	list, err := ListProfiles()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ProfileInfo{}
	for _, p := range list {
		got[p.Name] = p
	}
	if len(got) != 4 {
		t.Fatalf("got %d profiles: %+v", len(got), list)
	}
	if got["northstar"].APIKeySrc != SourceCmd || got["northstar"].Site != "ns" || got["northstar"].CAFile != "/etc/ca.pem" {
		t.Errorf("northstar: %+v", got["northstar"])
	}
	if got["plain"].APIKeySrc != SourceProfile || got["bare"].APIKeySrc != SourceNone || got["(default)"].Host != "home.local" {
		t.Errorf("unexpected: %+v", got)
	}
	// No secret anywhere in the listing.
	for _, p := range list {
		if strings.Contains(p.Host+p.Site+p.APIKeySrc+p.CAFile, fakeKey) {
			t.Fatal("secret leaked in profile listing")
		}
	}
}

func TestConfigShowSourceNeverHasKey(t *testing.T) {
	setup(t, nil, map[string]string{"UICTL_API_KEY": fakeKey, "UICTL_HOST": "h"}, "")
	cfg, _ := Load("")
	if cfg.APIKeySource() != SourceEnv {
		t.Fatalf("src %s", cfg.APIKeySource())
	}
}
