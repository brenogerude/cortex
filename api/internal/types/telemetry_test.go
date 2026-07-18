// internal/types/telemetry_test.go
package types

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResourceSnapshotFieldNames(t *testing.T) {
	b, _ := json.Marshal(ResourceSnapshot{
		Status: StatusHealthy,
		Lan:    Lan{Up: true, SpeedMbps: 1000, Iface: "end0"},
		Cpu:    CpuInfo{OverallPct: 5, Cores: []int{1}},
		Net:    []NetIface{{Iface: "end0", RxBps: 1, TxBps: 2}},
		// Processes must be non-empty so ProcInfo's rssBytes field appears.
		Processes: []ProcInfo{{Pid: 1, Name: "systemd", CpuPct: 0.3, RssBytes: 12}},
	})
	for _, want := range []string{`"uptimeSec"`, `"overallPct"`, `"rxBps"`, `"txBps"`, `"speedMbps"`, `"load1"`, `"rssBytes"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
}
