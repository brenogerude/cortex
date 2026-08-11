// internal/types/health.go
package types

// Threshold is one metric's limits, in percent: at or above WarnPct the metric
// is a warning, at or above CritPct it is critical (shown as "Unhealthy").
type Threshold struct {
	WarnPct int `json:"warnPct"`
	CritPct int `json:"critPct"`
}

// HealthThresholds are the user-set limits for the two metrics that decide the
// system status.
type HealthThresholds struct {
	Cpu Threshold `json:"cpu"`
	Mem Threshold `json:"mem"`
}

// HealthFrame is one event on the System Health stream: the live metrics, the
// status of each judged against the current thresholds, and the full process
// table.
type HealthFrame struct {
	At         string           `json:"at"`
	Status     SystemStatus     `json:"status"`
	CpuPct     int              `json:"cpuPct"`
	CpuStatus  SystemStatus     `json:"cpuStatus"`
	Cores      []int            `json:"cores"`
	MemPct     float64          `json:"memPct"`
	MemStatus  SystemStatus     `json:"memStatus"`
	Mem        MemBreakdown     `json:"mem"`
	CpuTempC   int              `json:"cpuTempC"`
	UptimeSec  int64            `json:"uptimeSec"`
	Load1      float64          `json:"load1"`
	Load5      float64          `json:"load5"`
	Load15     float64          `json:"load15"`
	Gpu        *Accel           `json:"gpu"`
	Npu        *Accel           `json:"npu"`
	Vpu        *Vpu             `json:"vpu"`
	Processes  []ProcInfo       `json:"processes"`
	Thresholds HealthThresholds `json:"thresholds"`
}

// KillSignal is the signal the UI may send: TERM asks the process to exit,
// KILL ends it at once.
type KillSignal string

const (
	SignalTerm KillSignal = "TERM"
	SignalKill KillSignal = "KILL"
)

// KillRequest is the body of POST /api/processes/:pid/kill.
type KillRequest struct {
	Signal KillSignal `json:"signal"`
}

// KillResult answers a kill: which process got which signal.
type KillResult struct {
	Pid    int        `json:"pid"`
	Name   string     `json:"name"`
	Signal KillSignal `json:"signal"`
}
