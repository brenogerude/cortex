// api/lib/host/host.go - the ONLY place the host inspection commands are named
// (cat/awk over /proc, /sys and the NPU's debugfs). Read-only; no mutation. Runs the commands
// directly on the host, isolating the command surface from core per the
// lib_boundary rule.
package host

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// Section markers split the one-shot output into per-source blocks. A single
// batched command means one host invocation per collection tick.
const (
	mMem  = "@@MEM"
	mUp   = "@@UP"
	mLoad = "@@LOAD"
	mNet  = "@@NET"
	mTemp = "@@TEMP"
	mPs   = "@@PS"
	mLan  = "@@LAN"
	mAcc  = "@@ACCEL"
)

// script reads every telemetry source in one shell invocation. Order matches
// the split in Sample. Failures of optional sources (thermal, lan) are swallowed
// with 2>/dev/null so one missing file never drops the whole frame.
const script = `cat /proc/stat` +
	`; echo ` + mMem + `; cat /proc/meminfo` +
	`; echo ` + mUp + `; cat /proc/uptime` +
	`; echo ` + mLoad + `; cat /proc/loadavg` +
	`; echo ` + mNet + `; cat /proc/net/dev` +
	`; echo ` + mTemp + `; cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null` +
	`; echo ` + mPs + `; getconf PAGESIZE 2>/dev/null; cat /proc/[0-9]*/stat 2>/dev/null` +
	`; echo ` + mLan + `; D=$(awk '$2=="00000000"{print $1;exit}' /proc/net/route 2>/dev/null)` +
	`; printf '%s\n' "$D"` +
	`; cat /sys/class/net/$D/operstate 2>/dev/null` +
	`; cat /sys/class/net/$D/speed 2>/dev/null` +
	// Accelerators: the GPU's devfreq load ("<pct>@<hz>Hz"), the Rockchip NPU's
	// per-core load (debugfs, root only) and the gpu/npu thermal zones. Each
	// line is "<key> <value>"; a host without them prints nothing here.
	`; echo ` + mAcc +
	`; for f in /sys/class/devfreq/*gpu*/load; do [ -r "$f" ] && printf 'gpu %s\n' "$(cat "$f")"; done` +
	`; [ -r /sys/kernel/debug/rknpu/load ] && printf 'npu %s\n' "$(cat /sys/kernel/debug/rknpu/load)"` +
	`; for f in /sys/class/devfreq/*npu*/cur_freq; do [ -r "$f" ] && printf 'npu-freq %s\n' "$(cat "$f")"; done` +
	`; for z in /sys/class/thermal/thermal_zone*; do t=$(cat "$z/type" 2>/dev/null)` +
	`; case "$t" in gpu*|npu*) printf '%s %s\n' "$t" "$(cat "$z/temp" 2>/dev/null)";; esac; done` +
	// The Rockchip video engine (MPP): its engines, the open sessions (one
	// "device:" line each) and the decoder cores' finished-task counters.
	`; for d in /proc/mpp_service/*/; do [ -d "$d" ] && printf 'vpu-engine %s\n' "$(basename "$d")"; done` +
	`; [ -r /proc/mpp_service/sessions-summary ] && sed -n 's/^ *device: */vpu-session /p' /proc/mpp_service/sessions-summary` +
	`; for f in /proc/mpp_service/*/task_count; do [ -r "$f" ] && printf 'vpu-tasks %s %s\n' "$(basename "$(dirname "$f")")" "$(cat "$f")"; done; true`

// Raw is the unparsed text of each telemetry source, split by section marker.
type Raw struct {
	Stat    string
	Meminfo string
	Uptime  string
	Loadavg string
	NetDev  string
	Temp    string
	Ps      string
	Lan     string
	Accel   string
}

// Sample runs the batched command once and splits its output into sections. An
// error means the whole frame is unavailable (e.g. no /proc on a non-Linux
// host); the caller degrades to an empty snapshot.
func Sample(ctx context.Context) (Raw, error) {
	out, err := exec.CommandContext(ctx, "sh", "-c", script).Output()
	if err != nil {
		return Raw{}, fmt.Errorf("host sample: %w", err)
	}
	return split(string(out)), nil
}

// split carves the combined output at each marker line. The first block (before
// any marker) is /proc/stat; the rest follow the fixed marker order above.
func split(out string) Raw {
	stat, rest, _ := strings.Cut(out, mMem)
	mem, rest, _ := strings.Cut(rest, mUp)
	up, rest, _ := strings.Cut(rest, mLoad)
	load, rest, _ := strings.Cut(rest, mNet)
	net, rest, _ := strings.Cut(rest, mTemp)
	temp, rest, _ := strings.Cut(rest, mPs)
	ps, rest, _ := strings.Cut(rest, mLan)
	lan, acc, _ := strings.Cut(rest, mAcc)
	return Raw{
		Stat:    strings.TrimSpace(stat),
		Meminfo: strings.TrimSpace(mem),
		Uptime:  strings.TrimSpace(up),
		Loadavg: strings.TrimSpace(load),
		NetDev:  strings.TrimSpace(net),
		Temp:    strings.TrimSpace(temp),
		Ps:      strings.TrimSpace(ps),
		Lan:     strings.TrimSpace(lan),
		Accel:   strings.TrimSpace(acc),
	}
}
