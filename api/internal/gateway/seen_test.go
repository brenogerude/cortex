package gateway

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

func clientAt(t *testing.T, d types.GatewayData, ip string) types.GatewayClient {
	t.Helper()
	for _, c := range d.Clients {
		if c.IP == ip {
			return c
		}
	}
	t.Fatalf("no LAN device at %s in %+v", ip, d.Clients)
	return types.GatewayClient{}
}

func TestClientOnline(t *testing.T) {
	const at = "10.42.0.20" // dnsmasqLan reserves it for macTV
	testCases := []struct {
		name  string
		first map[int]string
		after time.Duration
		then  map[int]string
		want  bool
	}{
		{name: "GIVEN a quiet device that answered 3 minutes ago: WHEN listed -> THEN online", then: map[int]string{20: macTV + " STALE 180"}, want: true},
		{name: "GIVEN a device silent for 6 minutes: WHEN listed -> THEN offline", then: map[int]string{20: macTV + " STALE 360"}},
		{name: "GIVEN a device being checked that last answered long ago: WHEN listed -> THEN offline", then: map[int]string{20: macTV + " PROBE 900"}},
		{name: "GIVEN a device that never answered: WHEN listed -> THEN offline", then: map[int]string{}},
		{name: "GIVEN a sleeping phone that skips one check: WHEN listed 2 minutes later -> THEN still online",
			first: map[int]string{20: macTV + " REACHABLE 0"}, after: 2 * time.Minute, then: map[int]string{}, want: true},
		{name: "GIVEN a device turned off: WHEN listed 6 minutes later -> THEN offline",
			first: map[int]string{20: macTV + " REACHABLE 0"}, after: 6 * time.Minute, then: map[int]string{}},
		{name: "GIVEN another device answering at that address: WHEN listed -> THEN its owner is offline", then: map[int]string{20: macBook + " REACHABLE 0"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := keptDnsmasqLan(t)
			if tc.first != nil {
				r.host.Neigh = tc.first
				if _, err := r.s.Get(context.Background(), mgmt); err != nil {
					t.Fatal(err)
				}
				r.ahead = tc.after
			}
			r.host.Neigh = tc.then
			d, err := r.s.Get(context.Background(), mgmt)
			if err != nil {
				t.Fatal(err)
			}
			if got := clientAt(t, d, at).Reachable; got != tc.want {
				t.Fatalf("online = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNudgeClients(t *testing.T) {
	r := nasClients(t, map[int]string{101: macTV + " STALE 40"}, "1796549494 "+macBook+" 10.42.0.69 MacBook-Pro *\n")
	r.s.nudgeClients(context.Background())
	slices.Sort(r.nudged)
	// The TV still sits at .101 and is due to move to .20.
	if got := strings.Join(r.nudged, " "); got != "10.42.0.101 10.42.0.20 10.42.0.69" {
		t.Fatalf("nudged %q", got)
	}
}

func TestRenameClient(t *testing.T) {
	const lease = " 10.42.0.69 macbook-pro *\n"
	testCases := []struct {
		name, mac, to, ip string
		want              string
		wantRestart       bool
		wantErr           bool
	}{
		{name: "GIVEN a device on a DHCP lease: WHEN renamed -> THEN listed so at once, capitals kept, DHCP server untouched", mac: strings.ToUpper(macBook), to: " Breno Mac ", ip: "10.42.0.69", want: "Breno Mac"},
		{name: "GIVEN a device on a DHCP lease: WHEN its name is cleared -> THEN its own name is back", mac: macBook, to: "", ip: "10.42.0.69", want: "macbook-pro"},
		{name: "GIVEN a fixed IP: WHEN renamed -> THEN listed so at once and the DHCP server gets it", mac: macTV, to: "Den TV", ip: "10.42.0.20", want: "Den TV", wantRestart: true},
		{name: "GIVEN a fixed IP: WHEN only the capitals change -> THEN the DHCP server is not restarted", mac: macTV, to: "TV", ip: "10.42.0.20", want: "TV"},
		{name: "GIVEN a bad MAC: WHEN renamed -> THEN refused", mac: "zz", to: "x", wantErr: true},
		{name: "GIVEN a name over 64 characters: WHEN renamed -> THEN refused", mac: macBook, to: strings.Repeat("x", 65), wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := keptDnsmasqLan(t)
			// The TV renewed under its old name.
			if err := os.WriteFile(r.s.d.LeaseFile, []byte("1796549605 "+macTV+" 10.42.0.20 old-name *\n1796549494 "+macBook+lease), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := r.s.SetReservations(ctx, []types.DhcpReservation{{Name: "tv", MAC: macTV, IP: "10.42.0.20"}}, mgmt); err != nil {
				t.Fatal(err)
			}
			if _, err := r.s.Confirm(ctx, mgmt); err != nil {
				t.Fatal(err)
			}
			d, err := r.s.RenameClient(ctx, tc.mac, tc.to, mgmt)
			if tc.wantErr {
				if err == nil {
					t.Fatal("want an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := clientAt(t, d, tc.ip).Hostname; got != tc.want {
				t.Fatalf("listed as %q, want %q", got, tc.want)
			}
			if (d.Pending != nil) != tc.wantRestart {
				t.Fatalf("network change = %+v, want one: %v", d.Pending, tc.wantRestart)
			}
			again := New(Deps{Run: r.host.Run, ReadFile: r.read, StateFile: r.state, NetDir: r.dir, LeaseFile: r.s.d.LeaseFile})
			if got := again.givenNames(*again.cfg.Lan); got[macBook]+got[macTV] == "" {
				t.Fatal("the name must survive a restart")
			}
		})
	}
}

func TestNameOutlivesFixedAddress(t *testing.T) {
	ctx := context.Background()
	r := keptDnsmasqLan(t)
	r.host.Neigh = map[int]string{20: macTV + " REACHABLE"}
	set := func(rs ...types.DhcpReservation) types.GatewayData {
		if _, err := r.s.SetReservations(ctx, rs, mgmt); err != nil {
			t.Fatal(err)
		}
		d, err := r.s.Confirm(ctx, mgmt)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	set(types.DhcpReservation{Name: "Den TV", MAC: macTV, IP: "10.42.0.20"})
	if got := clientAt(t, set(), "10.42.0.20"); got.Hostname != "Den TV" || got.Reserved {
		t.Fatalf("GIVEN a named device: WHEN its fixed IP is removed -> THEN it keeps the name; got %+v", got)
	}
}
