package cluster

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func TestProgramOfAndArch(t *testing.T) {
	cases := []struct {
		given, when, then string
		agent             Agent
		arch              string
		wantProgram       string
		wantArch          string
	}{
		{given: "a joined node's core", when: "its program is named", then: "cortex-core",
			agent: Agent{Name: "opi5", Node: "opi5"}, arch: "aarch64", wantProgram: "cortex-core", wantArch: "arm64"},
		{given: "a joined storage daemon", when: "its program is named", then: "cortex-storaged",
			agent: Agent{Name: "opi5-storage", Node: "opi5"}, arch: "x86_64", wantProgram: "cortex-storaged", wantArch: "amd64"},
		{given: "a joined containers daemon", when: "its program is named", then: "cortex-containersd",
			agent: Agent{Name: "opi5-containers", Node: "opi5"}, arch: "x86_64", wantProgram: "cortex-containersd", wantArch: "amd64"},
		{given: "a CPU Cortex is not built for", when: "its arch is read", then: "none",
			agent: Agent{Name: "opi5-network", Node: "opi5"}, arch: "riscv64", wantProgram: "cortex-networkd", wantArch: ""},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := programOf(c.agent); got != c.wantProgram {
				t.Fatalf("programOf = %q, want %q", got, c.wantProgram)
			}
			if got := goArch(&types.HostSpecs{Arch: c.arch}); got != c.wantArch {
				t.Fatalf("goArch = %q, want %q", got, c.wantArch)
			}
		})
	}
}

func TestUpdateNodeRefusals(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		given, when, then string
		node, base        string
		noPrograms        bool
		wantIs            error
		wantErr           string
	}{
		{given: "a joined node", when: "an unknown node is updated", then: "not found",
			node: "ghost", base: base, wantIs: ErrNotFound},
		{given: "a joined node that is not online", when: "it is updated", then: "refused, nothing sent",
			node: "nas", base: base, wantIs: ErrInvalid, wantErr: "is not online"},
		{given: "a master address that is not a URL", when: "a node is updated", then: "refused",
			node: "nas", base: "nas; rm -rf /", wantIs: ErrInvalid, wantErr: "unusable master address"},
		{given: "a master without node programs", when: "a node is updated", then: "refused",
			node: "nas", base: base, noPrograms: true, wantIs: ErrInvalid, wantErr: "no node programs"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			if !c.noPrograms {
				s.d.NodeBinary = func(unit, arch string) (string, error) { return "/nonexistent/" + unit, nil }
			}
			tk, err := s.CreateJoin(types.JoinRequest{Name: "nas", Port: 9500}, base, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.ClaimJoin(ctx, tokenOf(t, tk.Command), "10.0.0.5", csrs(t, "core", "storage")); err != nil {
				t.Fatal(err)
			}
			_, err = s.UpdateNode(ctx, c.node, c.base, "")
			if !errors.Is(err, c.wantIs) || !strings.Contains(errString(err), c.wantErr) {
				t.Fatalf("err = %v, want %v containing %q", err, c.wantIs, c.wantErr)
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestUpdateTicketCannotJoin(t *testing.T) {
	cases := []struct {
		given, when, then string
		claim             bool
	}{
		{given: "an update ticket", when: "it is claimed for certificates", then: "gone", claim: true},
		{given: "an update ticket", when: "its join script is asked for", then: "gone"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			s.mu.Lock()
			s.joins = map[string]*joinTicket{}
			s.joins["tok"] = &joinTicket{node: "nas", expires: s.d.Now().Add(time.Minute), update: true}
			s.mu.Unlock()
			var err error
			if c.claim {
				_, err = s.ClaimJoin(context.Background(), "tok", "10.0.0.5", csrs(t, "core"))
			} else {
				_, err = s.JoinScript("tok", base)
			}
			if !errors.Is(err, ErrJoinGone) {
				t.Fatalf("err = %v, want ErrJoinGone", err)
			}
		})
	}
}

func TestUpdateAvailable(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "cortex-core-linux-arm64")
	if err := os.WriteFile(prog, []byte("new build"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum, err := fileSum(prog)
	if err != nil {
		t.Fatal(err)
	}
	arm := &types.HostSpecs{Arch: "aarch64"}
	cases := []struct {
		given, when, then string
		specs             *types.HostSpecs
		build             string
		want              bool
	}{
		{given: "a node running an older build", when: "the master compares", then: "update available", specs: arm, build: "old", want: true},
		{given: "a node running this master's build", when: "the master compares", then: "none", specs: arm, build: sum},
		{given: "a node too old to report its build", when: "the master compares", then: "none", specs: arm},
		{given: "a node with no specs", when: "the master compares", then: "none", build: "old"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "storage")
			s.d.NodeBinary = func(unit, arch string) (string, error) {
				return filepath.Join(dir, unit+"-linux-"+arch), nil
			}
			if got := s.updateAvailable("cortex-core", c.specs, c.build); got != c.want {
				t.Fatalf("updateAvailable = %v, want %v", got, c.want)
			}
		})
	}
}

func TestRestartOrder(t *testing.T) {
	cases := []struct {
		given, when, then string
		units, want       []string
	}{
		{given: "the core unit first", when: "ordered", then: "the core goes last",
			units: []string{"cortex-agent-opi5", "cortex-agent-opi5-storage", "cortex-agent-opi5-network"},
			want:  []string{"cortex-agent-opi5-storage", "cortex-agent-opi5-network", "cortex-agent-opi5"}},
		{given: "only the core", when: "ordered", then: "unchanged",
			units: []string{"cortex-agent-opi5"}, want: []string{"cortex-agent-opi5"}},
		{given: "no core unit", when: "ordered", then: "the order is kept",
			units: []string{"cortex-agent-opi5-storage"}, want: []string{"cortex-agent-opi5-storage"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := RestartOrder("opi5", c.units); strings.Join(got, " ") != strings.Join(c.want, " ") {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
