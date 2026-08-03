// internal/provider/host_telemetry.go
package provider

import (
	"context"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/health"
	"cortex/api/internal/types"
	"cortex/api/lib/host"
)

// HostTelemetry is the real, read-only telemetry source. It samples the host
// through lib/host once per tick and assembles a ResourceSnapshot.
//
// HostTelemetry samples the real host. CPU% and
// network throughput are rates, so they are computed as deltas against the
// previous sample; the first frame reports 0 for them until a second arrives.
type HostTelemetry struct {
	prevCPU   host.CpuStat
	prevTicks map[int]uint64
	prevNet   map[string]host.NetCounters
	prevTime  time.Time
	prevDec   uint64 // the video decoders' finished tasks at prevTime
	seeded    bool
	loggedErr bool
}

// NewHostTelemetry returns a collector with no prior sample.
func NewHostTelemetry() *HostTelemetry { return &HostTelemetry{} }

// Next collects one telemetry frame. On a sample error (e.g. no /proc on a
// non-Linux host) it logs once and returns a zeroed snapshot, resetting the
// delta state so the next successful sample starts clean.
func (h *HostTelemetry) Next(ctx context.Context) types.ResourceSnapshot {
	raw, err := host.Sample(ctx)
	if err != nil {
		if !h.loggedErr {
			log.Printf("host telemetry unavailable: %v", err)
			h.loggedErr = true
		}
		h.seeded = false
		return types.ResourceSnapshot{Status: types.StatusHealthy}
	}
	h.loggedErr = false

	now := time.Now()
	cpu := host.ParseStat(raw.Stat)
	net := host.ParseNetDev(raw.NetDev)
	mem := host.ParseMeminfo(raw.Meminfo)
	temp := host.ParseTemp(raw.Temp)

	overall, cores := h.cpuPercents(cpu)
	elapsed := now.Sub(h.prevTime).Seconds()
	nets := h.netRates(net, elapsed)

	pageSize, stats := host.ParseProcStats(raw.Ps)
	procs, ticks := h.procRates(stats, cpu, pageSize, mem.TotalBytes)

	accel := host.ParseAccel(raw.Accel)
	if accel.Vpu != nil && h.seeded && elapsed > 0 && accel.DecodeTasks >= h.prevDec {
		accel.Vpu.DecodeTasksPerSec = math.Round(float64(accel.DecodeTasks-h.prevDec)/elapsed*10) / 10
	}

	h.prevCPU, h.prevNet, h.prevTicks, h.prevTime, h.seeded = cpu, net, ticks, now, true
	h.prevDec = accel.DecodeTasks

	load := host.ParseLoadavg(raw.Loadavg)
	snap := types.ResourceSnapshot{
		UptimeSec: host.ParseUptime(raw.Uptime),
		Lan:       host.ParseLan(raw.Lan),
		Load1:     load.One,
		Load5:     load.Five,
		Load15:    load.Fifteen,
		Cpu:       types.CpuInfo{OverallPct: overall, Cores: cores},
		CpuTempC:  temp,
		Mem:       mem,
		Net:       nets,
		Processes: procs,
		Gpu:       accel.Gpu,
		Npu:       accel.Npu,
		Vpu:       accel.Vpu,
	}
	snap.Status, _, _ = health.Judge(snap, health.Defaults)
	return snap
}

// procRates turns cumulative per-process CPU ticks into a percentage of one
// core over the last interval (top's convention): the process's tick delta
// over the aggregate tick delta divided by the core count. A process seen for
// the first time, or the very first frame, reads 0. Rows come back sorted by
// CPU, then memory, descending. The returned map is the next frame's baseline.
func (h *HostTelemetry) procRates(stats []host.ProcStat, cpu host.CpuStat, pageSize, memTotal int64) ([]types.ProcInfo, map[int]uint64) {
	ticks := make(map[int]uint64, len(stats))
	perCore := 0.0
	if h.seeded && len(cpu.Cores) > 0 && cpu.Overall.Total > h.prevCPU.Overall.Total {
		perCore = float64(cpu.Overall.Total-h.prevCPU.Overall.Total) / float64(len(cpu.Cores))
	}
	out := make([]types.ProcInfo, 0, len(stats))
	for _, st := range stats {
		ticks[st.Pid] = st.Ticks
		pct := 0.0
		if prev, ok := h.prevTicks[st.Pid]; ok && perCore > 0 && st.Ticks >= prev {
			pct = math.Round(float64(st.Ticks-prev)/perCore*1000) / 10
		}
		rss := st.RssPages * pageSize
		memPct := 0.0
		if memTotal > 0 {
			memPct = math.Round(float64(rss)/float64(memTotal)*1000) / 10
		}
		out = append(out, types.ProcInfo{
			Pid:      st.Pid,
			Name:     st.Name,
			CpuPct:   pct,
			MemPct:   memPct,
			RssBytes: rss,
			Kernel:   st.Pid == 2 || st.Ppid == 2,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CpuPct != out[j].CpuPct {
			return out[i].CpuPct > out[j].CpuPct
		}
		return out[i].RssBytes > out[j].RssBytes
	})
	return out, ticks
}

// cpuPercents turns two cumulative /proc/stat samples into busy percentages for
// the aggregate and each core. Before the first delta (or on a zero/negative
// total delta, e.g. counters unchanged) it reports 0.
func (h *HostTelemetry) cpuPercents(cur host.CpuStat) (int, []int) {
	cores := make([]int, len(cur.Cores))
	if h.seeded {
		for i := range cur.Cores {
			if i < len(h.prevCPU.Cores) {
				cores[i] = busyPct(h.prevCPU.Cores[i], cur.Cores[i])
			}
		}
	}
	overall := 0
	if h.seeded {
		overall = busyPct(h.prevCPU.Overall, cur.Overall)
	}
	return overall, cores
}

// busyPct is the non-idle fraction between two cpu samples, as a 0-100 int.
func busyPct(prev, cur host.CpuTimes) int {
	totalDelta := int64(cur.Total) - int64(prev.Total)
	idleDelta := int64(cur.Idle) - int64(prev.Idle)
	if totalDelta <= 0 {
		return 0
	}
	busy := float64(totalDelta-idleDelta) / float64(totalDelta) * 100
	if busy < 0 {
		busy = 0
	}
	if busy > 100 {
		busy = 100
	}
	return int(busy + 0.5)
}

// netRates turns cumulative per-interface byte counters into bytes per second,
// using the elapsed wall time between samples. Interfaces are returned in stable
// name order. Before the first delta, rates are 0.
func (h *HostTelemetry) netRates(cur map[string]host.NetCounters, elapsed float64) []types.NetIface {
	names := make([]string, 0, len(cur))
	for name := range cur {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]types.NetIface, 0, len(names))
	for _, name := range names {
		if isVirtualIface(name) {
			continue
		}
		c := cur[name]
		var rx, tx int64
		if h.seeded && elapsed > 0 {
			if p, ok := h.prevNet[name]; ok {
				rx = perSec(c.RxBytes-p.RxBytes, elapsed)
				tx = perSec(c.TxBytes-p.TxBytes, elapsed)
			}
		}
		out = append(out, types.NetIface{Iface: name, RxBps: rx, TxBps: tx})
	}
	return out
}

// isVirtualIface hides the churn of container plumbing (docker bridges and veth
// pairs) so the panel shows only real links: physical NICs and the VPN. The
// prefixes are Docker's own naming (br-<hash>, veth<hash>, docker0).
func isVirtualIface(name string) bool {
	for _, p := range []string{"veth", "br-", "docker"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// perSec divides a byte delta by elapsed seconds, clamping a negative delta
// (counter reset or interface reappearing) to 0.
func perSec(delta int64, elapsed float64) int64 {
	if delta < 0 {
		return 0
	}
	return int64(float64(delta) / elapsed)
}
