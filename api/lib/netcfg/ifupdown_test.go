package netcfg

import "testing"

const debianInterfaces = `source /etc/network/interfaces.d/*

# The loopback network interface
auto lo
iface lo inet loopback

# The primary network interface
allow-hotplug eno1
iface eno1 inet dhcp
	hostname nas
iface eno1 inet6 auto
`

func TestIfupdownRelease(t *testing.T) {
	testCases := []struct {
		name, given, port, want string
		changed                 bool
	}{
		{name: "GIVEN the Debian default: WHEN eno1 is released -> THEN its hotplug line and both stanzas are commented, lo kept",
			given: debianInterfaces, port: "eno1", changed: true,
			want: `source /etc/network/interfaces.d/*

# The loopback network interface
auto lo
iface lo inet loopback

# The primary network interface
#cortex-networkd eno1: allow-hotplug eno1
#cortex-networkd eno1: iface eno1 inet dhcp
#cortex-networkd eno1: 	hostname nas
#cortex-networkd eno1: iface eno1 inet6 auto
`},
		{name: "GIVEN an auto line naming two ports: WHEN one is released -> THEN a generated line keeps the other",
			given: "auto lo eno1\niface lo inet loopback\n", port: "eno1", changed: true,
			want: "#cortex-networkd eno1: auto lo eno1\n#cortex-networkd eno1 added:\nauto lo\niface lo inet loopback\n"},
		{name: "GIVEN a port ifupdown does not manage: WHEN released -> THEN nothing changes",
			given: debianInterfaces, port: "enx02000000000b", want: debianInterfaces},
		{name: "GIVEN eno1 already released: WHEN released again -> THEN nothing changes",
			given: "#cortex-networkd eno1: allow-hotplug eno1\n", port: "eno1", want: "#cortex-networkd eno1: allow-hotplug eno1\n"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := IfupdownRelease(tc.given, tc.port)
			if got != tc.want || changed != tc.changed {
				t.Fatalf("got changed=%v\n%s\nwant changed=%v\n%s", changed, got, tc.changed, tc.want)
			}
			if !changed {
				return
			}
			back, ok := IfupdownReturn(got, tc.port)
			if !ok || back != tc.given {
				t.Fatalf("return: ok=%v\n%s\nwant the original\n%s", ok, back, tc.given)
			}
		})
	}
}

func TestIfupdownReturnKeepsOtherPorts(t *testing.T) {
	both, _ := IfupdownRelease("allow-hotplug eno1\niface eno1 inet dhcp\nauto eth1\niface eth1 inet dhcp\n", "eno1")
	both, _ = IfupdownRelease(both, "eth1")
	got, changed := IfupdownReturn(both, "eno1")
	want := "allow-hotplug eno1\niface eno1 inet dhcp\n#cortex-networkd eth1: auto eth1\n#cortex-networkd eth1: iface eth1 inet dhcp\n"
	if !changed || got != want {
		t.Fatalf("GIVEN two released ports: WHEN eno1 returns -> THEN eth1 stays released; got\n%s", got)
	}
}
