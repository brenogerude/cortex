package gateway

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"cortex/api/internal/types"
)

// acctListed is `nft -j list table inet cortex_acct` as nftables 1.1.3
// printed it on the router, with one counted client.
const acctListed = `{"nftables": [{"metainfo": {"version": "1.1.3", "release_name": "Commodore Bullmoose #4", "json_schema_version": 1}}, ` +
	`{"table": {"family": "inet", "name": "cortex_acct", "handle": 2}}, ` +
	`{"chain": {"family": "inet", "table": "cortex_acct", "name": "forward", "handle": 1, "type": "filter", "hook": "forward", "prio": 10, "policy": "accept"}}, ` +
	`{"set": {"family": "inet", "name": "up", "table": "cortex_acct", "type": "ipv4_addr", "handle": 2, "size": 4096, "flags": ["dynamic"], "elem": [{"elem": {"val": "10.42.0.10", "counter": {"packets": 3, "bytes": 300}}}]}}, ` +
	`{"set": {"family": "inet", "name": "down", "table": "cortex_acct", "type": "ipv4_addr", "handle": 3, "size": 4096, "flags": ["dynamic"]}}]}`

func TestUsbAttach(t *testing.T) {
	testCases := []struct {
		name  string
		setup func(r *rig)
		iface string
		want  *types.UsbAttach
	}{
		{
			name:  "GIVEN the RTL8153 on USB 3: WHEN the page loads -> THEN its card shows the adapter, its id, port, link speed and USB version",
			iface: FakeUsbNIC,
			want:  &types.UsbAttach{Product: "Realtek USB 10/100/1000 LAN", ID: "0bda:8153", Port: "2-1", SpeedMbps: 5000, Version: "3.00"},
		},
		{
			name: "GIVEN the adapter on a USB 2 port: WHEN the page loads -> THEN the link speed is 480",
			setup: func(r *rig) {
				_ = os.WriteFile(filepath.Join(r.etc, "usb", "2-1", "speed"), []byte("480\n"), 0o644)
				_ = os.WriteFile(filepath.Join(r.etc, "usb", "2-1", "version"), []byte(" 2.10\n"), 0o644)
			},
			iface: FakeUsbNIC,
			want:  &types.UsbAttach{Product: "Realtek USB 10/100/1000 LAN", ID: "0bda:8153", Port: "2-1", SpeedMbps: 480, Version: "2.10"},
		},
		{
			name: "GIVEN a usb-ethernet port whose device has no USB ancestor: WHEN the page loads -> THEN it has no USB details",
			setup: func(r *rig) {
				dev := filepath.Join(r.etc, "sys", FakeUsbNIC, "device")
				_ = os.Remove(dev)
				_ = os.MkdirAll(filepath.Join(r.etc, "platform", "eth"), 0o755)
				_ = os.Symlink(filepath.Join(r.etc, "platform", "eth"), dev)
			},
			iface: FakeUsbNIC,
		},
		{
			name:  "GIVEN the built-in WAN port: WHEN the page loads -> THEN it has no USB details",
			iface: "end1",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			if tc.setup != nil {
				tc.setup(r)
			}
			d, err := r.s.Get(context.Background(), mgmt)
			if err != nil {
				t.Fatal(err)
			}
			if got := link(d, tc.iface).Usb; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestAcctTable(t *testing.T) {
	const write = "nft table inet cortex_acct {}; delete table inet cortex_acct; table inet cortex_acct { "
	testCases := []struct {
		name       string
		edit       func(r *rig)
		wantSubnet string // the fake's table ("" = none)
		wantWrites int    // table replacements during the pass
	}{
		{
			name:       "GIVEN a LAN with no table (a reboot): WHEN forwarding is ensured -> THEN the counting table is put back for its subnet",
			edit:       func(r *rig) { r.host.acct = "" },
			wantSubnet: "10.42.0.0/24", wantWrites: 1,
		},
		{
			name:       "GIVEN the table in place: WHEN forwarding is ensured -> THEN nothing is written",
			wantSubnet: "10.42.0.0/24",
		},
		{
			name:       "GIVEN the table for an old subnet: WHEN forwarding is ensured -> THEN it is replaced",
			edit:       func(r *rig) { r.host.acct = "10.43.0.0/24" },
			wantSubnet: "10.42.0.0/24", wantWrites: 1,
		},
		{
			name: "GIVEN no LAN: WHEN forwarding is ensured -> THEN the table is removed",
			edit: func(r *rig) { r.s.cfg.Lan = nil },
		},
		{
			name: "GIVEN no LAN and no table: WHEN forwarding is ensured -> THEN nothing is written",
			edit: func(r *rig) { r.s.cfg.Lan, r.host.acct = nil, "" },
		},
		{
			name:       "GIVEN a host without nft: WHEN forwarding is ensured -> THEN it is left alone",
			edit:       func(r *rig) { r.host.acct, r.host.Fail["nft list"] = "", errNoNft },
			wantSubnet: "",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := keptDnsmasqLan(t)
			if r.host.acct != "10.42.0.0/24" {
				t.Fatalf("GIVEN a confirmed LAN -> THEN its table exists; got %q", r.host.acct)
			}
			if tc.edit != nil {
				tc.edit(r)
			}
			before := strings.Count(callsOf(r.host), write)
			if err := r.s.EnsureForward(context.Background()); err != nil {
				t.Fatal(err)
			}
			if r.host.acct != tc.wantSubnet {
				t.Fatalf("table subnet %q want %q", r.host.acct, tc.wantSubnet)
			}
			if n := strings.Count(callsOf(r.host), write) - before; n != tc.wantWrites {
				t.Fatalf("%d table writes want %d", n, tc.wantWrites)
			}
		})
	}
}

var errNoNft = &os.PathError{Op: "exec", Path: "nft", Err: os.ErrNotExist}

func TestClientTraffic(t *testing.T) {
	type step struct {
		after   time.Duration       // since the previous page load
		traffic map[int][2]uint64   // host -> sent, received bytes
		want    map[string][2]int64 // ip -> UpBps, DownBps
	}
	testCases := []struct {
		name  string
		steps []step
		gone  []string // counters deleted from the table
	}{
		{
			name: "GIVEN two readings 2 s apart: WHEN the page loads -> THEN each client shows bytes/s sent and received (a device waiting to move, from the address it holds), idle ones 0",
			steps: []step{
				{traffic: map[int][2]uint64{101: {1000, 5000}, 150: {700, 700}},
					want: map[string][2]int64{"10.42.0.20": {0, 0}, "10.42.0.150": {0, 0}}},
				{after: 2 * time.Second, traffic: map[int][2]uint64{101: {5000, 25000}, 150: {700, 700}},
					want: map[string][2]int64{"10.42.0.20": {2000, 10000}, "10.42.0.150": {0, 0}}},
			},
		},
		{
			name: "GIVEN the counters went back (table replaced): WHEN the page loads -> THEN the rate is 0, not negative",
			steps: []step{
				{traffic: map[int][2]uint64{150: {9000, 9000}}},
				{after: 2 * time.Second, traffic: map[int][2]uint64{150: {100, 100}},
					want: map[string][2]int64{"10.42.0.150": {0, 0}}},
			},
		},
		{
			name: "GIVEN two page loads within a second: WHEN the second loads -> THEN it keeps the last rates",
			steps: []step{
				{traffic: map[int][2]uint64{150: {0, 0}}},
				{after: 2 * time.Second, traffic: map[int][2]uint64{150: {4000, 8000}},
					want: map[string][2]int64{"10.42.0.150": {2000, 4000}}},
				{after: 100 * time.Millisecond, traffic: map[int][2]uint64{150: {4000, 8000}},
					want: map[string][2]int64{"10.42.0.150": {2000, 4000}}},
			},
		},
		{
			name: "GIVEN a counted address that is no longer a client: WHEN the page loads -> THEN its counters are deleted",
			steps: []step{
				{traffic: map[int][2]uint64{150: {10, 10}, 77: {500, 500}},
					want: map[string][2]int64{"10.42.0.150": {0, 0}}},
			},
			gone: []string{"10.42.0.77"},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := keptDnsmasqLan(t)
			now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
			r.s.d.Now = func() time.Time { return now }
			r.s.acctPrev = nil // Cortex just started: no reading yet
			for i, st := range tc.steps {
				now = now.Add(st.after)
				r.host.Traffic = st.traffic
				d, err := r.s.Get(context.Background(), mgmt)
				if err != nil {
					t.Fatal(err)
				}
				seen := 0
				for _, c := range d.Clients {
					w, ok := st.want[c.IP]
					if !ok {
						continue
					}
					seen++
					if c.UpBps != w[0] || c.DownBps != w[1] {
						t.Fatalf("step %d: %s up %d down %d, want %v", i, c.IP, c.UpBps, c.DownBps, w)
					}
				}
				if seen != len(st.want) {
					t.Fatalf("step %d: %d of %d clients listed: %+v", i, seen, len(st.want), d.Clients)
				}
			}
			for _, ip := range tc.gone {
				if !r.host.acctGone[ip] || !strings.Contains(callsOf(r.host), "delete element inet cortex_acct up { "+ip+" }") {
					t.Fatalf("%s not deleted; calls:\n%s", ip, callsOf(r.host))
				}
			}
		})
	}
}

func TestParseAcct(t *testing.T) {
	testCases := []struct {
		name string
		out  string
		want map[string]acctReading
		err  bool
	}{
		{
			name: "GIVEN the router's listing with one client in up only: WHEN parsed -> THEN its sent bytes are read and it is marked in up",
			out:  acctListed,
			want: map[string]acctReading{"10.42.0.10": {up: 300, inUp: true}},
		},
		{
			name: "GIVEN an empty table: WHEN parsed -> THEN no clients",
			out:  `{"nftables": [{"set": {"name": "up"}}, {"set": {"name": "down"}}]}`,
			want: map[string]acctReading{},
		},
		{
			name: "GIVEN output that is not JSON: WHEN parsed -> THEN an error",
			out:  "Error: No such file or directory",
			err:  true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseAcct(tc.out)
			if (err != nil) != tc.err {
				t.Fatalf("err %v", err)
			}
			if !tc.err && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestPerSecond(t *testing.T) {
	testCases := []struct {
		name      string
		cur, prev uint64
		dt        time.Duration
		want      int64
	}{
		{name: "GIVEN 3000 bytes over 1.5 s: WHEN rated -> THEN 2000 bytes/s", cur: 4000, prev: 1000, dt: 1500 * time.Millisecond, want: 2000},
		{name: "GIVEN an unchanged counter: WHEN rated -> THEN 0", cur: 1000, prev: 1000, dt: time.Second, want: 0},
		{name: "GIVEN a counter reset: WHEN rated -> THEN 0", cur: 10, prev: 1000, dt: time.Second, want: 0},
		{name: "GIVEN no time passed: WHEN rated -> THEN 0", cur: 2000, prev: 1000, dt: 0, want: 0},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := perSecond(tc.cur, tc.prev, tc.dt); got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
}

func TestAcctScript(t *testing.T) {
	testCases := []struct {
		name, subnet, want string
	}{
		{
			name:   "GIVEN the LAN 10.42.0.0/24: WHEN the table is rendered -> THEN it is the transaction checked on nftables 1.1.3",
			subnet: "10.42.0.0/24",
			want: "table inet cortex_acct {}; delete table inet cortex_acct; table inet cortex_acct { " +
				"set up { type ipv4_addr; size 4096; flags dynamic; }; set down { type ipv4_addr; size 4096; flags dynamic; }; " +
				"chain forward { type filter hook forward priority filter + 10; policy accept; " +
				"ip saddr 10.42.0.0/24 add @up { ip saddr counter }; ip daddr 10.42.0.0/24 add @down { ip daddr counter }; }; }",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := acctScript(tc.subnet); got != tc.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
