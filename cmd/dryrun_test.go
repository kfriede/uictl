package cmd

import (
	"strings"
	"testing"

	"github.com/kfriede/uictl/internal/config"
)

func TestDryRunTargetShowsProfileHostSite(t *testing.T) {
	got := dryRunTarget(&config.Config{Profile: "northstar", Host: "192.168.1.1", Site: "default", APIKey: "SECRET-KEY"})
	for _, want := range []string{"profile=northstar", "host=192.168.1.1", "site=default"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q missing %q", got, want)
		}
	}
	if strings.Contains(got, "SECRET-KEY") {
		t.Error("key leaked in dry-run target")
	}
	if !strings.Contains(dryRunTarget(&config.Config{}), "profile=(none)") {
		t.Error("empty profile not shown")
	}
}
