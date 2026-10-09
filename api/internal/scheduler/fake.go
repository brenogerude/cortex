// internal/scheduler/fake.go - an in-memory crontab(1) and systemctl
// list-timers for the dev loop (SYSTEM_MOCK=1) and the tests.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"cortex/api/lib/cron"
)

// FakeCrontab holds each user's crontab text.
type FakeCrontab struct {
	mu       sync.Mutex
	Tabs     map[string]string
	Timers   string
	Installs []string // users, in install order
	Refuse   string   // non-empty: crontab refuses every install with this
}

// NewFakeCrontab seeds the server's real shape: one job for manager, none for
// root, plus two systemd timers.
func NewFakeCrontab() *FakeCrontab {
	return &FakeCrontab{
		Tabs: map[string]string{
			"manager": "# m h  dom mon dow   command\n0 1 * * * /home/manager/disk-utils/sync-disks.sh --sync\n" +
				cron.DisabledPrefix + "*/30 * * * * /home/manager/bin/check-ups.sh\n",
		},
		Timers: `[{"next":1794787200000000,"last":1794783601530806,"unit":"logrotate.timer","activates":"logrotate.service"},` +
			`{"next":0,"last":0,"unit":"apport-autoreport.timer","activates":"apport-autoreport.service"}]`,
	}
}

// Run answers `crontab -l -u <user>` and `systemctl list-timers`.
func (f *FakeCrontab) Run(_ context.Context, argv []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(argv) == 4 && argv[0] == "crontab" && argv[1] == "-l":
		t, ok := f.Tabs[argv[3]]
		if !ok {
			return "no crontab for " + argv[3], errors.New("exit status 1")
		}
		return t, nil
	case len(argv) > 1 && argv[0] == "systemctl" && argv[1] == "list-timers":
		return f.Timers, nil
	}
	return "", fmt.Errorf("fake crontab: unexpected %v", argv)
}

// RunInput answers `crontab -u <user> -`.
func (f *FakeCrontab) RunInput(_ context.Context, argv []string, stdin string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(argv) != 4 || argv[0] != "crontab" || argv[3] != "-" {
		return "", fmt.Errorf("fake crontab: unexpected %v", argv)
	}
	if f.Refuse != "" {
		return f.Refuse, errors.New("exit status 1")
	}
	if !strings.HasSuffix(stdin, "\n") {
		return "new crontab file is missing newline before EOF, can't install.", errors.New("exit status 1")
	}
	f.Tabs[argv[2]] = stdin
	f.Installs = append(f.Installs, argv[2])
	return "", nil
}
