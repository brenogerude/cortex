package cluster

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cortex/api/internal/types"
)

func TestKeepSpecs(t *testing.T) {
	sp := types.HostSpecs{OS: "Armbian", Kernel: "6.1.115-vendor-rk35xx", Arch: "aarch64"}
	cases := []struct {
		given, when, then string
		stored            *types.HostSpecs
		wantSave          bool
	}{
		{given: "an agent with no specs kept", when: "it reports its specs", then: "they are saved", wantSave: true},
		{given: "an agent whose specs are kept", when: "it reports the same", then: "agents.json is not rewritten", stored: &sp},
		{given: "an agent after a kernel upgrade", when: "it reports a new kernel", then: "they are saved",
			stored: &types.HostSpecs{OS: "Armbian", Kernel: "6.1.99", Arch: "aarch64"}, wantSave: true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "")
			s.mu.Lock()
			s.st.Agents = append(s.st.Agents, Agent{Name: "opi5", Host: "10.42.0.2", Port: 9450, Joined: true, Node: "opi5", Specs: c.stored})
			s.mu.Unlock()
			saves := 0
			s.d.OnSave = func() { saves++ }
			s.mu.Lock()
			s.keepSpecsLocked("opi5", sp)
			kept := s.st.Agents[len(s.st.Agents)-1].Specs
			s.mu.Unlock()
			if (saves > 0) != c.wantSave || kept == nil || *kept != sp {
				t.Fatalf("saves %d kept %+v, want save %v", saves, kept, c.wantSave)
			}
			// A restarted master shows them before the node answers.
			s.mu.Lock()
			s.connectLocked(s.st.Agents[len(s.st.Agents)-1])
			got := s.live["opi5"].info.Specs
			s.mu.Unlock()
			if got == nil || *got != sp {
				t.Fatalf("live specs %+v before any Hello", got)
			}
		})
	}
}

func TestRefreshSpecsLocal(t *testing.T) {
	cases := []struct {
		given, when, then string
		err               error
		none              bool
		wantErr           string
	}{
		{given: "the master's host", when: "its specs are refreshed", then: "probed again"},
		{given: "a probe that fails", when: "refreshed", then: "its error", err: errors.New("sh: not found"), wantErr: "not found"},
		{given: "a master that cannot probe", when: "refreshed", then: "refused", none: true, wantErr: "cannot read"},
		{given: "an instance that is not linked", when: "refreshed", then: "not found", wantErr: ErrNotFound.Error()},
	}
	for i, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "")
			probes := 0
			s.d.RefreshSpecs = func(context.Context) (types.HostSpecs, error) {
				probes++
				return types.HostSpecs{Kernel: "6.12"}, c.err
			}
			if c.none {
				s.d.RefreshSpecs = nil
			}
			node := "local"
			if i == 3 {
				node = "ghost"
			}
			_, err := s.RefreshSpecs(context.Background(), node)
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			if c.wantErr == "" && probes != 1 {
				t.Fatalf("probes = %d", probes)
			}
		})
	}
}
