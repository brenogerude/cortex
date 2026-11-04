package gateway

import (
	"context"
	"errors"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

const (
	macBook  = "02:00:00:00:00:09"
	macPhone = "02:00:00:00:00:01"
	macTV    = "02:00:00:00:00:07" // dnsmasqLan reserves 10.42.0.20 for it
)

// nasClients replays the NAS: two devices each seen at the address they had
// before (STALE) and the one they have now, leased by Cortex's dnsmasq.
func nasClients(t *testing.T, neigh map[int]string, leases string) *rig {
	t.Helper()
	r := keptDnsmasqLan(t)
	r.host.Neigh = neigh
	if err := os.WriteFile(r.s.d.LeaseFile, []byte(leases), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

func clientIPs(d types.GatewayData) []string {
	var ips []string
	for _, c := range d.Clients {
		ips = append(ips, c.IP)
	}
	sort.Strings(ips)
	return ips
}

func TestCleanClients(t *testing.T) {
	testCases := []struct {
		name       string
		neigh      map[int]string
		leases     string
		wantIPs    []string
		wantLeases string // lease file afterwards
	}{
		{
			name:       "GIVEN two devices also seen at their old addresses: WHEN cleaned -> THEN only the leased addresses stay",
			neigh:      map[int]string{2: macPhone + " REACHABLE", 94: macPhone + " STALE", 69: macBook + " REACHABLE", 15: macBook + " STALE"},
			leases:     "1796549605 " + macPhone + " 10.42.0.2 nas *\n1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
			wantIPs:    []string{"10.42.0.2", "10.42.0.20", "10.42.0.69"},
			wantLeases: "1796549605 " + macPhone + " 10.42.0.2 nas *\n1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
		},
		{
			name:       "GIVEN a device given a fixed address that still holds its old one: WHEN cleaned -> THEN it stays one entry waiting to move, its lease kept",
			neigh:      map[int]string{101: macTV + " REACHABLE"},
			leases:     "1796549605 " + macTV + " 10.42.0.101 tv *\n1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
			wantIPs:    []string{"10.42.0.20", "10.42.0.69"},
			wantLeases: "1796549605 " + macTV + " 10.42.0.101 tv *\n1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
		},
		{
			name:       "GIVEN a device already on its fixed address with its old lease left: WHEN cleaned -> THEN the old lease is dropped",
			neigh:      map[int]string{20: macTV + " REACHABLE"},
			leases:     "1796549605 " + macTV + " 10.42.0.101 tv *\n1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
			wantIPs:    []string{"10.42.0.20", "10.42.0.69"},
			wantLeases: "1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
		},
		{
			name:       "GIVEN no duplicates: WHEN cleaned -> THEN nothing changes",
			neigh:      map[int]string{69: macBook + " REACHABLE"},
			leases:     "1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
			wantIPs:    []string{"10.42.0.20", "10.42.0.69"},
			wantLeases: "1796549494 " + macBook + " 10.42.0.69 MacBook-Pro *\n",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := nasClients(t, tc.neigh, tc.leases)
			d, err := r.s.CleanClients(context.Background(), mgmt)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(clientIPs(d), " "); got != strings.Join(tc.wantIPs, " ") {
				t.Fatalf("clients = %s, want %s", got, strings.Join(tc.wantIPs, " "))
			}
			b, _ := os.ReadFile(r.s.d.LeaseFile)
			if string(b) != tc.wantLeases {
				t.Fatalf("leases =\n%s\nwant\n%s", b, tc.wantLeases)
			}
			if r.host.UnitActive("cortex-dnsmasq.service") != true {
				t.Fatal("dnsmasq must be running again after the lease edit")
			}
		})
	}
}

func TestForgetClient(t *testing.T) {
	testCases := []struct {
		name    string
		ip      string
		wantErr bool
		wantIPs []string
	}{
		{name: "GIVEN a stale old address: WHEN forgotten -> THEN it leaves the list", ip: "10.42.0.15", wantIPs: []string{"10.42.0.20", "10.42.0.69"}},
		{name: "GIVEN a leased address: WHEN forgotten -> THEN its lease and entry go", ip: "10.42.0.69", wantIPs: []string{"10.42.0.15", "10.42.0.20"}},
		{name: "GIVEN a fixed address: WHEN forgotten -> THEN refused", ip: "10.42.0.20", wantErr: true},
		{name: "GIVEN garbage: WHEN forgotten -> THEN refused", ip: "nope", wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := nasClients(t, map[int]string{69: macBook + " REACHABLE", 15: macBook + " STALE"}, "1796549494 "+macBook+" 10.42.0.69 MacBook-Pro *\n")
			d, err := r.s.ForgetClient(context.Background(), tc.ip, mgmt)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("want ErrInvalid, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(clientIPs(d), " "); got != strings.Join(tc.wantIPs, " ") {
				t.Fatalf("clients = %s, want %s", got, strings.Join(tc.wantIPs, " "))
			}
		})
	}
}

func TestSetReservations(t *testing.T) {
	testCases := []struct {
		name    string
		rs      []types.DhcpReservation
		wantErr bool
		want    int
	}{
		{name: "GIVEN a new fixed address: WHEN saved and kept -> THEN both reservations are stored", want: 2,
			rs: []types.DhcpReservation{{Name: "phone", MAC: macTV, IP: "10.42.0.20"}, {Name: "mac", MAC: macBook, IP: "10.42.0.30"}}},
		{name: "GIVEN every fixed address removed: WHEN saved and kept -> THEN none stored", rs: []types.DhcpReservation{}, want: 0},
		{name: "GIVEN a bad MAC: WHEN saved -> THEN refused", rs: []types.DhcpReservation{{MAC: "zz", IP: "10.42.0.30"}}, wantErr: true},
		{name: "GIVEN an address off the LAN: WHEN saved -> THEN refused", rs: []types.DhcpReservation{{MAC: macBook, IP: "192.168.1.30"}}, wantErr: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := keptDnsmasqLan(t)
			_, err := r.s.SetReservations(ctx, tc.rs, mgmt)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("want ErrInvalid, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			d, err := r.s.Confirm(ctx, mgmt)
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Lan.Reservations) != tc.want {
				t.Fatalf("reservations = %+v, want %d", d.Lan.Reservations, tc.want)
			}
		})
	}
}

func TestPendingMoves(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tv := func(ip string, reserved, lease, reach bool) types.GatewayClient {
		return types.GatewayClient{IP: ip, MAC: macTV, Hostname: "tv", Reserved: reserved, Lease: lease, Reachable: reach, Via: "wan"}
	}
	cases := []struct {
		given, when, then string
		list              []types.GatewayClient
		expires           map[string]int64
		leaseMin          int
		want              []types.GatewayClient
	}{
		{given: "a device given a fixed address that still holds its old lease", when: "listed", then: "one entry, the old address current; its renewal is overdue, so now",
			list:     []types.GatewayClient{tv("10.42.0.20", true, false, false), tv("10.42.0.101", false, true, true)},
			expires:  map[string]int64{"10.42.0.101": now.Add(4 * time.Hour).Unix()},
			leaseMin: 720,
			want: []types.GatewayClient{{IP: "10.42.0.20", MAC: macTV, Hostname: "tv", Reserved: true, Lease: true, Reachable: true, Via: "wan",
				CurrentIP: "10.42.0.101", RenewAt: now.UTC().Format(time.RFC3339)}}}, // overdue: any moment
		{given: "a lease that renews later", when: "listed", then: "RenewAt is lease end minus half the lease",
			list:     []types.GatewayClient{tv("10.42.0.20", true, false, false), tv("10.42.0.101", false, true, false)},
			expires:  map[string]int64{"10.42.0.101": now.Add(10 * time.Hour).Unix()},
			leaseMin: 720,
			want: []types.GatewayClient{{IP: "10.42.0.20", MAC: macTV, Hostname: "tv", Reserved: true, Lease: true, Via: "wan",
				CurrentIP: "10.42.0.101", RenewAt: now.Add(4 * time.Hour).UTC().Format(time.RFC3339)}}},
		{given: "a device only seen at its old address (no lease)", when: "listed", then: "folded, with no renewal time",
			list: []types.GatewayClient{tv("10.42.0.20", true, false, false), tv("10.42.0.101", false, false, true)},
			want: []types.GatewayClient{{IP: "10.42.0.20", MAC: macTV, Hostname: "tv", Reserved: true, Reachable: true, Via: "wan", CurrentIP: "10.42.0.101"}}},
		{given: "a device already on its fixed address", when: "listed", then: "left as is (a stale duplicate for Clean)",
			list: []types.GatewayClient{tv("10.42.0.20", true, false, true), tv("10.42.0.101", false, true, false)},
			want: []types.GatewayClient{tv("10.42.0.20", true, false, true), tv("10.42.0.101", false, true, false)}},
		{given: "a fixed address for a device not on the LAN", when: "listed", then: "left as is",
			list: []types.GatewayClient{tv("10.42.0.20", true, false, false)},
			want: []types.GatewayClient{tv("10.42.0.20", true, false, false)}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			got := pendingMoves(c.list, c.expires, c.leaseMin, now)
			if len(got) != len(c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("got %+v, want %+v", got[i], c.want[i])
				}
			}
		})
	}
}
