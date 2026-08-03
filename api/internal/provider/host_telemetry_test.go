// internal/provider/host_telemetry_test.go
package provider

import (
	"reflect"
	"testing"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/host"
)

// busyPct is the core CPU-delta math: half the jiffies busy -> 50%.
func TestBusyPct(t *testing.T) {
	prev := host.CpuTimes{Total: 1000, Idle: 800}
	cur := host.CpuTimes{Total: 1200, Idle: 900} // +200 total, +100 idle -> 50% busy
	if got := busyPct(prev, cur); got != 50 {
		t.Fatalf("busyPct = %d, want 50", got)
	}
	// No movement between samples reads as 0, never a divide-by-zero.
	if got := busyPct(cur, cur); got != 0 {
		t.Fatalf("busyPct(no delta) = %d, want 0", got)
	}
}

// Virtual docker plumbing must be hidden; physical NICs and the VPN kept.
func TestNetRatesHidesVirtualIfaces(t *testing.T) {
	h := NewHostTelemetry()
	cur := map[string]host.NetCounters{
		"end1":            {RxBytes: 1, TxBytes: 1},
		"tailscale0":      {RxBytes: 1, TxBytes: 1},
		"docker0":         {RxBytes: 1, TxBytes: 1},
		"br-000000000003": {RxBytes: 1, TxBytes: 1},
		"veth0000002":     {RxBytes: 1, TxBytes: 1},
	}
	got := h.netRates(cur, 1.0)
	names := make([]string, len(got))
	for i, n := range got {
		names[i] = n.Iface
	}
	want := []string{"end1", "tailscale0"}
	if len(names) != len(want) || names[0] != want[0] || names[1] != want[1] {
		t.Fatalf("ifaces = %v, want %v (docker/br/veth hidden)", names, want)
	}
}

func TestPerSec(t *testing.T) {
	if got := perSec(1000, 2.0); got != 500 {
		t.Fatalf("perSec = %d, want 500", got)
	}
	// A counter reset (negative delta) clamps to 0.
	if got := perSec(-5, 2.0); got != 0 {
		t.Fatalf("perSec(neg) = %d, want 0", got)
	}
}

// First frame reports 0 rates (no prior sample); the second frame computes the
// real deltas. Proves the stateful seeding without needing a live host.
func TestCpuAndNetRatesNeedTwoSamples(t *testing.T) {
	h := NewHostTelemetry()

	cpu1 := host.CpuStat{Overall: host.CpuTimes{Total: 1000, Idle: 800}, Cores: []host.CpuTimes{{Total: 500, Idle: 400}}}
	overall, cores := h.cpuPercents(cpu1)
	if overall != 0 || cores[0] != 0 {
		t.Fatalf("first frame cpu = %d/%v, want 0", overall, cores)
	}
	net1 := map[string]host.NetCounters{"end0": {RxBytes: 1000, TxBytes: 500}}
	if got := h.netRates(net1, 0); got[0].RxBps != 0 {
		t.Fatalf("first frame net = %+v, want 0 rates", got[0])
	}

	// Seed state as the collector would after a first successful sample.
	h.prevCPU, h.prevNet, h.prevTime, h.seeded = cpu1, net1, time.Now(), true

	cpu2 := host.CpuStat{Overall: host.CpuTimes{Total: 1200, Idle: 900}, Cores: []host.CpuTimes{{Total: 600, Idle: 450}}}
	overall, cores = h.cpuPercents(cpu2)
	if overall != 50 || cores[0] != 50 {
		t.Fatalf("second frame cpu = %d/%v, want 50", overall, cores)
	}
	net2 := map[string]host.NetCounters{"end0": {RxBytes: 3000, TxBytes: 1500}}
	got := h.netRates(net2, 2.0) // +2000 rx / 2s = 1000 Bps
	if got[0].Iface != "end0" || got[0].RxBps != 1000 || got[0].TxBps != 500 {
		t.Fatalf("second frame net = %+v, want end0 rx 1000 tx 500", got[0])
	}
}

func TestProcRates(t *testing.T) {
	// 4 cores; the aggregate advanced 400 ticks, so one core is 100 ticks.
	prevCPU := host.CpuStat{Overall: host.CpuTimes{Total: 1000}, Cores: make([]host.CpuTimes, 4)}
	curCPU := host.CpuStat{Overall: host.CpuTimes{Total: 1400}, Cores: make([]host.CpuTimes, 4)}
	cases := []struct {
		given  string
		seeded bool
		prev   map[int]uint64
		stats  []host.ProcStat
		want   []types.ProcInfo
	}{
		{
			given: "a seeded collector", seeded: true,
			prev: map[int]uint64{10: 100, 20: 500},
			stats: []host.ProcStat{
				{Pid: 10, Ppid: 1, Name: "smbd", Ticks: 150, RssPages: 1000},
				{Pid: 20, Ppid: 1, Name: "btrfs", Ticks: 520, RssPages: 10},
				{Pid: 30, Ppid: 1, Name: "new", Ticks: 999, RssPages: 1},
				{Pid: 40, Ppid: 2, Name: "kworker/0:1", Ticks: 0, RssPages: 0},
			},
			want: []types.ProcInfo{
				{Pid: 10, Name: "smbd", CpuPct: 50, MemPct: 10, RssBytes: 4_096_000},
				{Pid: 20, Name: "btrfs", CpuPct: 20, MemPct: 0.1, RssBytes: 40_960},
				{Pid: 30, Name: "new", CpuPct: 0, MemPct: 0, RssBytes: 4096},
				{Pid: 40, Name: "kworker/0:1", Kernel: true},
			},
		},
		{
			given: "the first frame", seeded: false,
			stats: []host.ProcStat{{Pid: 10, Ppid: 1, Name: "smbd", Ticks: 150, RssPages: 1000}},
			want:  []types.ProcInfo{{Pid: 10, Name: "smbd", MemPct: 10, RssBytes: 4_096_000}},
		},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN rates computed -> THEN per-core CPU and memory share", func(t *testing.T) {
			h := &HostTelemetry{prevCPU: prevCPU, prevTicks: tc.prev, seeded: tc.seeded}
			got, ticks := h.procRates(tc.stats, curCPU, 4096, 40_960_000)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v\nwant %+v", got, tc.want)
			}
			if len(ticks) != len(tc.stats) {
				t.Fatalf("baseline has %d pids, want %d", len(ticks), len(tc.stats))
			}
		})
	}
}
