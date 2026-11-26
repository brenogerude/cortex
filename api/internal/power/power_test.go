package power

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPrepare(t *testing.T) {
	cases := []struct {
		given, when, then string
		action            Action
		simulated         bool
		dryRunErr         error
		wantErr           string
		wantCmds          []string // after the returned func ran
	}{
		{given: "a real host", when: "a reboot is asked", then: "it is checked, then run",
			action: Reboot, wantCmds: []string{"systemctl --dry-run reboot", "systemctl reboot"}},
		{given: "a real host", when: "a shutdown is asked", then: "it is checked, then run",
			action: Poweroff, wantCmds: []string{"systemctl --dry-run poweroff", "systemctl poweroff"}},
		{given: "a host where the check fails", when: "a reboot is asked", then: "it is refused and nothing runs",
			action: Reboot, dryRunErr: errors.New("sudo: a password is required"), wantErr: "cannot reboot this machine",
			wantCmds: []string{"systemctl --dry-run reboot"}},
		{given: "a simulated host", when: "a shutdown is asked", then: "it is refused and nothing runs",
			action: Poweroff, simulated: true, wantErr: "simulated host"},
		{given: "any host", when: "an unknown action is asked", then: "it is refused and nothing runs",
			action: "suspend", wantErr: "reboot or poweroff"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			var mu sync.Mutex
			var cmds []string
			s := &Switch{Simulated: c.simulated, Delay: time.Millisecond,
				Run: func(_ context.Context, argv []string) (string, error) {
					mu.Lock()
					defer mu.Unlock()
					cmds = append(cmds, strings.Join(argv, " "))
					if argv[1] == "--dry-run" {
						return "", c.dryRunErr
					}
					return "", nil
				}}
			do, err := s.Prepare(context.Background(), c.action)
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err %v, want %q", err, c.wantErr)
			}
			if do != nil {
				do()
			}
			if strings.Join(cmds, "; ") != strings.Join(c.wantCmds, "; ") {
				t.Fatalf("ran %q, want %q", cmds, c.wantCmds)
			}
		})
	}
}
