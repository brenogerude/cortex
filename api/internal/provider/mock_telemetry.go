// internal/provider/mock_telemetry.go
package provider

import (
	"context"
	"math"
	"math/rand"
	"sort"
	"strings"

	"cortex/api/internal/health"
	"cortex/api/internal/types"
)

const (
	ramTotal = 8 * 1024 * 1024 * 1024 // Orange Pi 5, 8 GB
	cores    = 6
)

// MockTelemetry is the dev-only telemetry source, selected by TELEMETRY_MOCK=1
// (see pkg/shared/base/wiring.go). It random-walks a plausible Orange Pi profile so the UI's
// braille graphs and meters have live series on hosts without /proc (macOS
// dev). Never enabled on a real host: the real path is HostTelemetry.
type MockTelemetry struct {
	prev *types.ResourceSnapshot
}

func NewMockTelemetry() *MockTelemetry { return &MockTelemetry{} }

func walk(prev, delta, min, max float64) float64 {
	next := prev + (rand.Float64()*2-1)*delta
	return math.Max(min, math.Min(max, next))
}
func clampPct(n float64) int { return int(math.Max(2, math.Min(98, math.Round(n)))) }

type procSeed struct {
	pid  int
	name string
	cpu  float64
	rss  float64
}

var procSeeds = []procSeed{
	{1, "systemd", 0.3, 12_000_000}, {412, "smbd", 6.4, 88_000_000},
	{501, "tailscaled", 3.1, 64_000_000}, {733, "btrfs-transacti", 1.2, 9_000_000},
	{902, "cortex", 2.0, 41_000_000}, {1044, "vite", 8.7, 210_000_000},
	{1190, "node", 4.5, 180_000_000}, {1322, "sshd", 0.1, 7_000_000},
	{1450, "avahi-daemon", 0.2, 5_000_000}, {1601, "cron", 0.0, 3_000_000},
	{1777, "smartd", 0.4, 6_000_000}, {1899, "kworker/0:2", 1.0, 4_000_000},
}

// Next produces one synthetic frame; ctx is unused but matches HostTelemetry's
// signature so the two sources are interchangeable behind TelemetrySource.
func (m *MockTelemetry) Next(_ context.Context) types.ResourceSnapshot {
	prev := m.prev
	coreVals := make([]int, cores)
	for i := range cores {
		base := 12 + float64(i)*4 + rand.Float64()*10
		if prev != nil {
			base = float64(prev.Cpu.Cores[i])
		}
		coreVals[i] = clampPct(walk(base, 9, 2, 98))
	}
	sum := 0
	for _, c := range coreVals {
		sum += c
	}
	overall := sum / cores

	usedPct := 41.0
	if prev != nil {
		usedPct = float64(prev.Mem.UsedBytes) / ramTotal * 100
	}
	used := int64(float64(clampPct(walk(usedPct, 3, 10, 95))) / 100 * ramTotal)
	cache := int64(walk(prevOr(prev, func(p *types.ResourceSnapshot) float64 { return float64(p.Mem.CacheBytes) }, ramTotal*0.22), ramTotal*0.01, ramTotal*0.05, ramTotal*0.35))
	buffers := int64(walk(prevOr(prev, func(p *types.ResourceSnapshot) float64 { return float64(p.Mem.BuffersBytes) }, 260_000_000), 20_000_000, 120_000_000, 500_000_000))
	free := int64(math.Max(0, ramTotal-float64(used)-float64(cache)-float64(buffers)))

	net := []types.NetIface{
		{Iface: "end0",
			RxBps: int64(walk(prevNet(prev, 0, true, 9_000_000), 3_000_000, 100_000, 118_000_000)),
			TxBps: int64(walk(prevNet(prev, 0, false, 2_000_000), 1_500_000, 50_000, 60_000_000))},
		{Iface: "tailscale0",
			RxBps: int64(walk(prevNet(prev, 1, true, 400_000), 300_000, 0, 12_000_000)),
			TxBps: int64(walk(prevNet(prev, 1, false, 250_000), 200_000, 0, 8_000_000))},
	}

	procs := make([]types.ProcInfo, len(procSeeds))
	for i, s := range procSeeds {
		cpu, rss := s.cpu, s.rss
		if prev != nil {
			for _, p := range prev.Processes {
				if p.Pid == s.pid {
					cpu, rss = p.CpuPct, float64(p.RssBytes)
				}
			}
		}
		rssNext := int64(math.Max(0, walk(rss, s.rss*0.05+1_000_000, 0, s.rss*1.6+8_000_000)))
		procs[i] = types.ProcInfo{
			Pid:      s.pid,
			Name:     s.name,
			CpuPct:   math.Round(math.Max(0, walk(cpu, 2.5, 0, 60))*10) / 10,
			MemPct:   math.Round(float64(rssNext)/ramTotal*1000) / 10,
			RssBytes: rssNext,
			Kernel:   strings.HasPrefix(s.name, "kworker") || strings.HasPrefix(s.name, "btrfs-"),
		}
	}
	sort.Slice(procs, func(i, j int) bool { return procs[i].CpuPct > procs[j].CpuPct })

	tempFloor := 40 + float64(overall)*0.45
	temp := clampTemp(walk(prevTemp(prev, tempFloor), 2.5, 35, 95))

	uptime := int64(1_512_300)
	load1, load5, load15 := 0.6, 0.5, 0.4
	if prev != nil {
		uptime = prev.UptimeSec
		load1, load5, load15 = prev.Load1, prev.Load5, prev.Load15
	}

	// A small GPU load (the desktop compositor is off on a server) and an NPU that
	// sits idle with bursts on its three cores, like a periodic inference job.
	gpuPct := 6.0
	npuCores := []float64{0, 0, 0}
	if prev != nil && prev.Gpu != nil && prev.Npu != nil {
		gpuPct = float64(prev.Gpu.Pct)
		for i := range npuCores {
			npuCores[i] = float64(prev.Npu.Cores[i])
		}
	}
	gpu := &types.Accel{Pct: int(math.Round(walk(gpuPct, 4, 0, 40))), Cores: []int{}, FreqMHz: 1000, TempC: temp - 3}
	npu := &types.Accel{Cores: make([]int, len(npuCores)), FreqMHz: 1000, TempC: temp - 2}
	sumNpu := 0
	for i, c := range npuCores {
		next := walk(c*0.6, 6, 0, 100)
		if rand.Float64() < 0.08 {
			next = 60 + rand.Float64()*40
		}
		npu.Cores[i] = int(math.Round(next))
		sumNpu += npu.Cores[i]
	}
	npu.Pct = sumNpu / len(npuCores)

	snap := types.ResourceSnapshot{
		Gpu:       gpu,
		Npu:       npu,
		UptimeSec: uptime + 2,
		Lan:       types.Lan{Up: true, SpeedMbps: 1000, Iface: "end0"},
		Load1:     math.Round(math.Max(0, walk(load1, 0.15, 0, cores))*100) / 100,
		Load5:     math.Round(math.Max(0, walk(load5, 0.05, 0, cores))*100) / 100,
		Load15:    math.Round(math.Max(0, walk(load15, 0.02, 0, cores))*100) / 100,
		Cpu:       types.CpuInfo{OverallPct: overall, Cores: coreVals},
		CpuTempC:  temp,
		Mem:       types.MemBreakdown{UsedBytes: used, CacheBytes: cache, BuffersBytes: buffers, FreeBytes: free, TotalBytes: ramTotal},
		Net:       net,
		Processes: procs,
	}
	snap.Status, _, _ = health.Judge(snap, health.Defaults)
	m.prev = &snap
	return snap
}

func prevOr(p *types.ResourceSnapshot, get func(*types.ResourceSnapshot) float64, def float64) float64 {
	if p == nil {
		return def
	}
	return get(p)
}
func prevNet(p *types.ResourceSnapshot, idx int, rx bool, def float64) float64 {
	if p == nil || idx >= len(p.Net) {
		return def
	}
	if rx {
		return float64(p.Net[idx].RxBps)
	}
	return float64(p.Net[idx].TxBps)
}

func clampTemp(n float64) int { return int(math.Max(35, math.Min(95, math.Round(n)))) }
func prevTemp(p *types.ResourceSnapshot, def float64) float64 {
	if p == nil {
		return def
	}
	return float64(p.CpuTempC)
}
