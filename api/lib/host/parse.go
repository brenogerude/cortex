// api/lib/host/parse.go - pure parsers over the /proc and /sys text captured by
// Sample. No I/O, no command names; every function is total (bad input yields
// zero values, never a panic) so a partial frame degrades field by field.
package host

import (
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// CpuTimes is one cpu line's cumulative jiffies: total across all states and
// the idle portion. A percentage is a delta of two of these (see provider).
type CpuTimes struct {
	Total uint64
	Idle  uint64
}

// CpuStat is the aggregate cpu plus one entry per core, in /proc/stat order.
type CpuStat struct {
	Overall CpuTimes
	Cores   []CpuTimes
}

// ParseStat reads /proc/stat cpu lines. The bare "cpu" line is the aggregate;
// "cpu0".."cpuN" are per-core. Idle counts idle + iowait (fields 4 and 5).
func ParseStat(text string) CpuStat {
	var out CpuStat
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var total, idle uint64
		for i := 1; i < len(f); i++ {
			n, _ := strconv.ParseUint(f[i], 10, 64)
			total += n
			if i == 4 || i == 5 { // idle, iowait
				idle += n
			}
		}
		t := CpuTimes{Total: total, Idle: idle}
		if f[0] == "cpu" {
			out.Overall = t
		} else {
			out.Cores = append(out.Cores, t)
		}
	}
	return out
}

// ParseMeminfo reads /proc/meminfo (kB values) into a byte breakdown. "used"
// mirrors `free`: total - free - buffers - (cached + reclaimable slab).
func ParseMeminfo(text string) types.MemBreakdown {
	kv := map[string]int64{}
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(val)
		if len(fields) == 0 {
			continue
		}
		n, _ := strconv.ParseInt(fields[0], 10, 64)
		kv[key] = n * 1024 // kB -> bytes
	}
	total := kv["MemTotal"]
	free := kv["MemFree"]
	buffers := kv["Buffers"]
	cache := kv["Cached"] + kv["SReclaimable"]
	used := total - free - buffers - cache
	if used < 0 {
		used = 0
	}
	return types.MemBreakdown{
		UsedBytes:    used,
		CacheBytes:   cache,
		BuffersBytes: buffers,
		FreeBytes:    free,
		TotalBytes:   total,
	}
}

// ParseUptime reads the first float of /proc/uptime (seconds since boot).
func ParseUptime(text string) int64 {
	f := strings.Fields(text)
	if len(f) == 0 {
		return 0
	}
	sec, _ := strconv.ParseFloat(f[0], 64)
	return int64(sec)
}

// Loadavg is the 1, 5 and 15 minute load averages from /proc/loadavg.
type Loadavg struct {
	One     float64
	Five    float64
	Fifteen float64
}

// ParseLoadavg reads the first three fields of /proc/loadavg. Missing or bad
// fields read as 0.
func ParseLoadavg(text string) Loadavg {
	f := strings.Fields(text)
	at := func(i int) float64 {
		if i >= len(f) {
			return 0
		}
		v, _ := strconv.ParseFloat(f[i], 64)
		return v
	}
	return Loadavg{One: at(0), Five: at(1), Fifteen: at(2)}
}

// NetCounters is one interface's cumulative rx/tx byte totals.
type NetCounters struct {
	RxBytes int64
	TxBytes int64
}

// ParseNetDev reads /proc/net/dev into per-interface cumulative byte counters,
// keyed by interface name. The loopback "lo" is skipped. Rates are a delta of
// two of these over elapsed time (see provider).
func ParseNetDev(text string) map[string]NetCounters {
	out := map[string]NetCounters{}
	for _, line := range strings.Split(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || name == "" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseInt(f[0], 10, 64) // recv bytes
		tx, _ := strconv.ParseInt(f[8], 10, 64) // transmit bytes
		out[name] = NetCounters{RxBytes: rx, TxBytes: tx}
	}
	return out
}

// ParseTemp reads a thermal_zone temp file (milli-degC) into whole deg C. An
// empty or unreadable value yields 0 (the source is optional).
func ParseTemp(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	milli, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return milli / 1000
}

// ProcStat is one process from /proc/<pid>/stat: identity, parent, cumulative
// CPU ticks (utime + stime) and resident pages. A CPU percentage is a delta of
// two Ticks samples over elapsed CPU time (see provider).
type ProcStat struct {
	Pid      int
	Ppid     int
	Name     string
	Ticks    uint64
	RssPages int64
}

// ParseProcStats reads the PS block: the page size on the first line, then one
// /proc/<pid>/stat line per process. The name sits in parentheses and may hold
// spaces or parentheses itself, so fields are counted from the LAST ')'.
// Malformed lines are dropped. A missing page size falls back to 4096.
func ParseProcStats(text string) (pageSize int64, procs []ProcStat) {
	pageSize = 4096
	lines := strings.Split(text, "\n")
	if len(lines) > 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64); err == nil && n > 0 {
			pageSize = n
			lines = lines[1:]
		}
	}
	for _, line := range lines {
		open := strings.IndexByte(line, '(')
		close := strings.LastIndexByte(line, ')')
		if open < 0 || close < open {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(line[:open]))
		if err != nil {
			continue
		}
		// After ')': state(0) ppid(1) ... utime(11) stime(12) ... rss(21).
		f := strings.Fields(line[close+1:])
		if len(f) < 22 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		utime, _ := strconv.ParseUint(f[11], 10, 64)
		stime, _ := strconv.ParseUint(f[12], 10, 64)
		rss, _ := strconv.ParseInt(f[21], 10, 64)
		procs = append(procs, ProcStat{
			Pid: pid, Ppid: ppid, Name: line[open+1 : close],
			Ticks: utime + stime, RssPages: rss,
		})
	}
	return pageSize, procs
}

// ParseLan reads the LAN block: interface name, operstate, link speed (Mbps),
// one per line in that order. A negative or missing speed reports 0.
func ParseLan(text string) types.Lan {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	get := func(i int) string {
		if i < len(lines) {
			return strings.TrimSpace(lines[i])
		}
		return ""
	}
	iface := get(0)
	up := get(1) == "up"
	speed, _ := strconv.Atoi(get(2))
	if speed < 0 {
		speed = 0
	}
	return types.Lan{Up: up, SpeedMbps: speed, Iface: iface}
}

// Accel is the parsed accelerator block: GPU and NPU load, clock and
// temperature. A nil pointer means the host exposes no such counter.
type Accel struct {
	Gpu *types.Accel
	Npu *types.Accel
	// Vpu is nil without a video engine. DecodeTasks is the decoder cores'
	// cumulative finished-task count; the caller turns it into a rate.
	Vpu         *types.Vpu
	DecodeTasks uint64
}

// vpuKind sorts a video engine (an MPP engine folder, or a session's device
// name such as "fdc38100.rkvdec-core") into decode, encode or process.
func vpuKind(name string) string {
	switch {
	case strings.Contains(name, "dec"), strings.Contains(name, "vdpu"), strings.Contains(name, "av1d"), strings.Contains(name, "jpegd"):
		return "decode"
	case strings.Contains(name, "enc"), strings.Contains(name, "vepu"), strings.Contains(name, "jpege"):
		return "encode"
	case strings.Contains(name, "iep"), strings.Contains(name, "rga"):
		return "process"
	}
	return ""
}

// ParseAccel reads the "<key> <value>" lines of the accelerator section:
//
//	gpu 37@1000000000Hz                         devfreq load: busy % and clock
//	npu NPU load:  Core0: 12%, Core1:  0%, ...  rknpu debugfs, one % per core
//	npu-freq 1000000000                         NPU clock in Hz
//	gpu-thermal 37000 / npu-thermal 37923       milli-degC
//	vpu-engine rkvdec-core0                     a video engine the host has
//	vpu-session fdc38100.rkvdec-core            one open video session
//	vpu-tasks rkvdec-core0 33034                finished tasks of an engine
//
// The NPU's own devfreq load is not used: the rknpu driver reports it as 100
// while idle, so only the debugfs per-core figure is trusted.
func ParseAccel(text string) Accel {
	var a Accel
	var gpuTemp, npuTemp, npuFreq int
	sessions := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch {
		case key == "gpu" && a.Gpu == nil:
			if g, ok := parseDevfreqLoad(val); ok {
				a.Gpu = &g
			}
		case key == "npu" && a.Npu == nil:
			if n, ok := parseNpuLoad(val); ok {
				a.Npu = &n
			}
		case key == "npu-freq":
			hz, _ := strconv.ParseInt(val, 10, 64)
			npuFreq = int(hz / 1_000_000)
		case strings.HasPrefix(key, "gpu") && strings.HasSuffix(key, "thermal"):
			gpuTemp = ParseTemp(val)
		case strings.HasPrefix(key, "npu") && strings.HasSuffix(key, "thermal"):
			npuTemp = ParseTemp(val)
		case key == "vpu-engine":
			if a.Vpu == nil {
				a.Vpu = &types.Vpu{Engines: []string{}}
			}
			a.Vpu.Engines = append(a.Vpu.Engines, val)
		case key == "vpu-session":
			sessions[vpuKind(val)]++
		case key == "vpu-tasks":
			name, n, _ := strings.Cut(val, " ")
			if c, err := strconv.ParseUint(strings.TrimSpace(n), 10, 64); err == nil && vpuKind(name) == "decode" {
				a.DecodeTasks += c
			}
		}
	}
	if a.Vpu != nil {
		a.Vpu.Decoding, a.Vpu.Encoding, a.Vpu.Processing = sessions["decode"], sessions["encode"], sessions["process"]
	}
	if a.Gpu != nil {
		a.Gpu.TempC = gpuTemp
	}
	if a.Npu != nil {
		a.Npu.TempC, a.Npu.FreqMHz = npuTemp, npuFreq
	}
	return a
}

// parseDevfreqLoad reads a devfreq load file: "<pct>@<hz>Hz".
func parseDevfreqLoad(v string) (types.Accel, bool) {
	pctS, hzS, _ := strings.Cut(v, "@")
	pct, err := strconv.Atoi(strings.TrimSpace(pctS))
	if err != nil {
		return types.Accel{}, false
	}
	hz, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(hzS), "Hz"), 10, 64)
	return types.Accel{Pct: clamp100(pct), Cores: []int{}, FreqMHz: int(hz / 1_000_000)}, true
}

// parseNpuLoad reads the rknpu debugfs load: every "<n>%" is one core (a
// single-core NPU prints just "NPU load: 12%"). Pct is the core average.
func parseNpuLoad(v string) (types.Accel, bool) {
	_, body, ok := strings.Cut(v, ":")
	if !ok {
		return types.Accel{}, false
	}
	cores := []int{}
	for _, f := range strings.FieldsFunc(body, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !strings.HasSuffix(f, "%") {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(f, "%"))
		if err != nil {
			continue
		}
		cores = append(cores, clamp100(n))
	}
	if len(cores) == 0 {
		return types.Accel{}, false
	}
	sum := 0
	for _, c := range cores {
		sum += c
	}
	return types.Accel{Pct: (sum + len(cores)/2) / len(cores), Cores: cores}, true
}

func clamp100(n int) int {
	if n < 0 {
		return 0
	}
	if n > 100 {
		return 100
	}
	return n
}
