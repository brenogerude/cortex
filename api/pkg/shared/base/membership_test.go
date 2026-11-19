package base

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/pkg/shared/rpc"
)

func TestInstalledModules(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		given, when, then string
		dirs              []string // installed beside the core, each with a setup.toml
		bare              []string // directories with no setup.toml
		down              map[string]bool
		want              []string // name state address
	}{
		{given: "a node with its storage module installed and running", when: "listed", then: "storage is online, reached locally",
			dirs: []string{"opi5", "opi5-storage"},
			want: []string{"opi5-storage online local"}},
		{given: "network and storage installed, network stopped", when: "listed", then: "both, network offline with the reason",
			dirs: []string{"opi5", "opi5-network", "opi5-storage"}, down: map[string]bool{"opi5-network": true},
			want: []string{"opi5-network offline local", "opi5-storage online local"}},
		{given: "only the core installed", when: "listed", then: "no module",
			dirs: []string{"opi5"}, want: []string{}},
		{given: "another node's module and a leftover directory", when: "listed", then: "neither is this node's",
			dirs: []string{"opi5", "pi4-storage"}, bare: []string{"opi5-network"}, want: []string{}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range c.dirs {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, d, "setup.toml"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range c.bare {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			status := func(_ context.Context, part string) (*rpc.StatusReply, error) {
				if c.down[part] {
					return nil, errors.New("connection refused")
				}
				return &rpc.StatusReply{Node: part, UptimeSec: 60}, nil
			}
			got := []string{}
			for _, m := range installedModules(dir, "opi5", "opi5", status, now) {
				got = append(got, m.Name+" "+m.State+" "+m.Address)
				if m.Node != "opi5" || m.Host != "local" || len(m.Capabilities) != 1 || !strings.HasSuffix(m.Name, m.Capabilities[0]) {
					t.Fatalf("summary %+v", m)
				}
				if (m.State == "offline") != (m.Error != "") {
					t.Fatalf("state %s with error %q", m.State, m.Error)
				}
			}
			if strings.Join(got, "; ") != strings.Join(c.want, "; ") {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
