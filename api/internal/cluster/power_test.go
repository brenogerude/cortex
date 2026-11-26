package cluster

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"cortex/api/internal/power"
)

func TestPowerNode(t *testing.T) {
	cases := []struct {
		given, when, then string
		node, action      string
		noPower           bool
		prepareErr        error
		wantErr           string
		wantRan           string
	}{
		{given: "the master's own host", when: "restarted", then: "this host reboots",
			node: "local", action: "reboot", wantRan: "reboot"},
		{given: "the master's own host", when: "shut down", then: "this host powers off",
			node: "local", action: "poweroff", wantRan: "poweroff"},
		{given: "any instance", when: "an unknown action is asked", then: "refused before anything runs",
			node: "local", action: "suspend", wantErr: "reboot or poweroff"},
		{given: "a host where the check fails", when: "restarted", then: "its error, nothing runs",
			node: "local", action: "reboot", prepareErr: errors.New("cannot reboot this machine: sudo: a password is required"), wantErr: "password is required"},
		{given: "a simulated master", when: "shut down", then: "refused as invalid",
			node: "local", action: "poweroff", prepareErr: fmt.Errorf("%w: a simulated host", power.ErrInvalid), wantErr: "simulated host"},
		{given: "a master that cannot switch its host", when: "restarted", then: "refused",
			node: "local", action: "reboot", noPower: true, wantErr: "cannot reboot its host"},
		{given: "an instance that is not linked", when: "restarted", then: "not found",
			node: "ghost", action: "reboot", wantErr: ErrNotFound.Error()},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			s, _, _ := newMaster(t, "")
			ran := make(chan string, 1)
			s.d.Power = func(_ context.Context, action string) (func(), error) {
				if c.prepareErr != nil {
					return nil, c.prepareErr
				}
				return func() { ran <- action }, nil
			}
			if c.noPower {
				s.d.Power = nil
			}
			err := s.PowerNode(context.Background(), c.node, c.action)
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			got := ""
			if c.wantRan != "" {
				got = <-ran
			}
			if got != c.wantRan {
				t.Fatalf("ran %q, want %q", got, c.wantRan)
			}
		})
	}
}
