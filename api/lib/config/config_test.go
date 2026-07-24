// api/lib/config/config_test.go
package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "setup.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadParsesSectionsAndFallback(t *testing.T) {
	p := writeTemp(t, `
[intervals]
default     = "15s"
telemetry   = "5s"
drives      = "30s"

[storage]
dir       = "/srv/cortex/data"
retention = "24h"
`)
	c, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cases := []struct {
		dataset string
		want    time.Duration
	}{
		{"telemetry", 5 * time.Second},
		{"drives", 30 * time.Second},
		{"unknown", 15 * time.Second}, // falls back to default
	}
	for _, tc := range cases {
		if got := c.Interval(tc.dataset); got != tc.want {
			t.Errorf("Interval(%q) = %v, want %v", tc.dataset, got, tc.want)
		}
	}
	if c.StorageDir() != "/srv/cortex/data" {
		t.Errorf("StorageDir = %q", c.StorageDir())
	}
	if c.Retention() != 24*time.Hour {
		t.Errorf("Retention = %v", c.Retention())
	}
}

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	c, err := Load("/does/not/exist.toml")
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if c.Interval("anything") != 15*time.Second {
		t.Errorf("default interval = %v, want 15s", c.Interval("anything"))
	}
	if c.StorageDir() != "/srv/cortex/data" {
		t.Errorf("default dir = %q", c.StorageDir())
	}
	if c.Retention() != 24*time.Hour {
		t.Errorf("default retention = %v", c.Retention())
	}
}

func TestIntervalOr(t *testing.T) {
	c, err := Load("/does/not/exist.toml")
	if err != nil {
		t.Fatal(err)
	}
	c.intervals["drives"] = 30 * time.Second
	testCases := []struct {
		given, then string
		dataset     string
		want        time.Duration
	}{
		{"a dataset named in setup.toml", "its own interval wins", "drives", 30 * time.Second},
		{"a dataset only covered by default", "the fallback wins, not the 15 s default", "disks", time.Minute},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN IntervalOr -> THEN "+tc.then, func(t *testing.T) {
			if got := c.IntervalOr(tc.dataset, time.Minute); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLoadNodeMaster(t *testing.T) {
	testCases := []struct {
		name     string
		body     string
		fallback bool
		want     bool
	}{
		{name: "GIVEN no [node] section: WHEN read -> THEN the fallback", body: "[storage]\ndir = \"/x\"\n", fallback: true, want: true},
		{name: "GIVEN master = false: WHEN read -> THEN false", body: "[node]\nmaster = false\n", fallback: true, want: false},
		{name: "GIVEN master = true: WHEN read -> THEN true", body: "[node]\nmaster = true\n", fallback: false, want: true},
		{name: "GIVEN a junk value: WHEN read -> THEN the fallback", body: "[node]\nmaster = maybe\n", fallback: false, want: false},
		{name: "GIVEN master under another section: WHEN read -> THEN ignored", body: "[storage]\nmaster = false\n", fallback: true, want: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(writeTemp(t, tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.Master(tc.fallback); got != tc.want {
				t.Errorf("Master = %v, want %v", got, tc.want)
			}
		})
	}
}
