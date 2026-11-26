package hostname

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRenameHosts(t *testing.T) {
	cases := []struct {
		given, when, then string
		text, old, name   string
		want              string
	}{
		{given: "a Debian hosts file naming the old host", when: "renamed", then: "the name is swapped, the rest kept",
			text: "127.0.0.1\tlocalhost\n127.0.1.1\tcortex\n::1\tlocalhost ip6-localhost\n", old: "cortex", name: "nas",
			want: "127.0.0.1\tlocalhost\n127.0.1.1\tnas\n::1\tlocalhost ip6-localhost\n"},
		{given: "the auto-heal line with its comment", when: "renamed", then: "the comment stays",
			text: "127.0.1.1 NAS # added by Cortex auto-heal\n", old: "NAS", name: "nas",
			want: "127.0.1.1\tnas # added by Cortex auto-heal\n"},
		{given: "a hosts file with no line for the host", when: "renamed", then: "the 127.0.1.1 line is added",
			text: "127.0.0.1\tlocalhost\n", old: "cortex", name: "nas",
			want: "127.0.0.1\tlocalhost\n127.0.1.1\tnas # added by Cortex (sudo resolves the hostname here)\n"},
		{given: "a line with aliases", when: "renamed", then: "only the old name changes",
			text: "127.0.1.1\tcortex.lan cortex\n", old: "cortex", name: "nas",
			want: "127.0.1.1\tcortex.lan\tnas\n"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			if got := renameHosts(c.text, c.old, c.name); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestSet(t *testing.T) {
	cases := []struct {
		given, when, then string
		name, avahiConf   string
		avahiActive       bool
		wantErr           string
		wantCmds          []string
		wantHosts         string
	}{
		{given: "avahi running with no custom name", when: "renamed to Think-Centre", then: "hostnamectl, hosts and an avahi restart",
			name: " Think-Centre ", avahiActive: true,
			wantCmds:  []string{"hostnamectl set-hostname think-centre", "systemctl is-active avahi-daemon", "systemctl restart avahi-daemon"},
			wantHosts: "127.0.1.1\tthink-centre\n"},
		{given: "avahi announcing a custom name", when: "renamed", then: "avahi is left alone",
			name: "nas", avahiConf: "[server]\nhost-name=cortex\n", avahiActive: true,
			wantCmds: []string{"hostnamectl set-hostname nas"}, wantHosts: "127.0.1.1\tnas\n"},
		{given: "a name with a space", when: "renamed", then: "it is refused and nothing runs",
			name: "Think Center", wantErr: "not a valid hostname", wantHosts: "127.0.1.1\told\n"},
		{given: "the current name", when: "renamed", then: "nothing runs",
			name: "OLD", wantHosts: "127.0.1.1\told\n"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			files := map[string]string{"/hosts": "127.0.1.1\told\n", "/avahi": c.avahiConf}
			var cmds []string
			r := &Renamer{
				HostsFile: "/hosts", AvahiConf: "/avahi",
				Hostname: func() (string, error) { return "old", nil },
				ReadFile: func(p string) ([]byte, error) { return []byte(files[p]), nil },
				WriteFile: func(p string, b []byte, _ os.FileMode) error {
					files[p] = string(b)
					return nil
				},
				Run: func(_ context.Context, argv []string) (string, error) {
					cmds = append(cmds, strings.Join(argv, " "))
					if strings.Join(argv, " ") == "systemctl is-active avahi-daemon" && c.avahiActive {
						return "active\n", nil
					}
					return "", nil
				},
			}
			err := r.Set(context.Background(), c.name)
			if (err == nil) != (c.wantErr == "") || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err %v, want %q", err, c.wantErr)
			}
			if strings.Join(cmds, "; ") != strings.Join(c.wantCmds, "; ") {
				t.Fatalf("ran %q, want %q", cmds, c.wantCmds)
			}
			if files["/hosts"] != c.wantHosts {
				t.Fatalf("hosts %q, want %q", files["/hosts"], c.wantHosts)
			}
		})
	}
}
