package joinnode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithServiceUser(t *testing.T) {
	const head = "[Unit]\nDescription=x\n\n[Service]\nExecStart=/srv/cortex-agent/cortex-core\nRestart=on-failure\n"
	const tail = "\n[Install]\nWantedBy=multi-user.target\n"
	cases := []struct {
		given, then, in, want string
		changed               bool
	}{
		{"a unit with no user", "User= and Group= close its [Service] section",
			head + tail, head + "User=cortex\nGroup=cortex\n" + tail, true},
		{"a unit running as root", "both lines name cortex",
			head + "User=root\nGroup=root\n" + tail, head + "User=cortex\nGroup=cortex\n" + tail, true},
		{"a unit already running as cortex", "it is left as it is",
			head + "User=cortex\nGroup=cortex\n" + tail, head + "User=cortex\nGroup=cortex\n" + tail, false},
		{"a [Service] section at the end of the file", "the lines are appended",
			"[Service]\nExecStart=/x", "[Service]\nExecStart=/x\nUser=cortex\nGroup=cortex", true},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN set to the service user -> THEN "+c.then, func(t *testing.T) {
			got, changed := withServiceUser(c.in)
			if got != c.want || changed != c.changed {
				t.Fatalf("got %v %q, want %v %q", changed, got, c.changed, c.want)
			}
		})
	}
}

func TestEnsureServiceUser(t *testing.T) {
	cases := []struct {
		given, then string
		fail        map[string]bool // commands that fail
		want        []string
		wantErr     string
	}{
		{"an account with passwordless sudo", "nothing changes", nil,
			[]string{"id -u cortex", "runuser -u cortex -- sudo -n true"}, ""},
		{"no account yet, sudo granted by its group", "the system account is created",
			map[string]bool{"id -u cortex": true},
			[]string{"id -u cortex", "useradd --system --user-group --shell /usr/sbin/nologin cortex", "runuser -u cortex -- sudo -n true"}, ""},
		{"useradd failing", "the join stops", map[string]bool{"id -u cortex": true, "useradd --system --user-group --shell /usr/sbin/nologin cortex": true},
			[]string{"id -u cortex", "useradd --system --user-group --shell /usr/sbin/nologin cortex"}, "create user cortex"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN ensured -> THEN "+c.then, func(t *testing.T) {
			var ran []string
			err := EnsureServiceUser(context.Background(), func(_ context.Context, argv ...string) error {
				cmd := strings.Join(argv, " ")
				ran = append(ran, cmd)
				if c.fail[cmd] {
					return errors.New("failed")
				}
				return nil
			})
			if (c.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			if strings.Join(ran, "|") != strings.Join(c.want, "|") {
				t.Fatalf("ran %v, want %v", ran, c.want)
			}
		})
	}
}

func TestDropRoot(t *testing.T) {
	const root = "[Service]\nExecStart=/x\n\n[Install]\nWantedBy=multi-user.target\n"
	const cortex = "[Service]\nExecStart=/x\nUser=cortex\nGroup=cortex\n\n[Install]\nWantedBy=multi-user.target\n"
	cases := []struct {
		given, then string
		units       map[string]string
		wantRun     []string
	}{
		{"a node whose units run as root", "they name cortex and reload",
			map[string]string{"cortex-agent-opi5": root, "cortex-agent-opi5-network": root, "cortex-agent-other": root},
			[]string{"id -u cortex", "runuser -u cortex -- sudo -n true", "systemctl daemon-reload"}},
		{"a node already on cortex", "nothing reloads",
			map[string]string{"cortex-agent-opi5": cortex},
			[]string{"id -u cortex", "runuser -u cortex -- sudo -n true"}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN it starts -> THEN "+c.then, func(t *testing.T) {
			dir, unitDir := t.TempDir(), t.TempDir()
			for u, body := range c.units {
				if err := os.WriteFile(filepath.Join(unitDir, u+".service"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var ran []string
			err := dropRoot(context.Background(), "opi5", dir, unitDir, func(_ context.Context, argv ...string) error {
				if argv[0] != "systemctl" || argv[1] != "restart" {
					ran = append(ran, strings.Join(argv, " "))
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(ran, "|") != strings.Join(c.wantRun, "|") {
				t.Fatalf("ran %v, want %v", ran, c.wantRun)
			}
			for u := range c.units {
				b, _ := os.ReadFile(filepath.Join(unitDir, u+".service"))
				mine := u == "cortex-agent-opi5" || strings.HasPrefix(u, "cortex-agent-opi5-")
				if got := strings.Contains(string(b), "User=cortex"); got != mine {
					t.Fatalf("%s runs as cortex = %v, want %v:\n%s", u, got, mine, b)
				}
			}
		})
	}
}
