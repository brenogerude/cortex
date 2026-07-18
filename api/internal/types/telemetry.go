// internal/types/telemetry.go
package types

type SystemStatus string

const (
	StatusHealthy  SystemStatus = "healthy"
	StatusWarning  SystemStatus = "warning"
	StatusCritical SystemStatus = "critical"
)

type CpuInfo struct {
	OverallPct int   `json:"overallPct"`
	Cores      []int `json:"cores"`
}
type MemBreakdown struct {
	UsedBytes    int64 `json:"usedBytes"`
	CacheBytes   int64 `json:"cacheBytes"`
	BuffersBytes int64 `json:"buffersBytes"`
	FreeBytes    int64 `json:"freeBytes"`
	TotalBytes   int64 `json:"totalBytes"`
}
type NetIface struct {
	Iface string `json:"iface"`
	RxBps int64  `json:"rxBps"`
	TxBps int64  `json:"txBps"`
}

// ProcInfo is one process. CpuPct is the share of ONE core over the last
// sample interval (top's convention, so a busy multi-threaded process can read
// above 100). MemPct is resident memory over total RAM. Kernel marks kernel
// threads, which can never be signalled from the UI.
type ProcInfo struct {
	Pid      int     `json:"pid"`
	Name     string  `json:"name"`
	CpuPct   float64 `json:"cpuPct"`
	MemPct   float64 `json:"memPct"`
	RssBytes int64   `json:"rssBytes"`
	Kernel   bool    `json:"kernel"`
}

// Accel is one accelerator (GPU or NPU): busy percent over the driver's last
// window, per-core load when the device reports it (the RK3588 NPU has three
// cores), clock in MHz and temperature in deg C (0 when unknown).
type Accel struct {
	Pct     int   `json:"pct"`
	Cores   []int `json:"cores"`
	FreqMHz int   `json:"freqMHz"`
	TempC   int   `json:"tempC"`
}

// Vpu is the hardware video engine (Rockchip MPP: video decoders and
// encoders, JPEG, image processing), a block separate from the GPU. The kernel
// exposes no busy percent for it, so it is read as open sessions per kind and
// the rate the decoder cores finish work units (0 on the first frame).
type Vpu struct {
	Engines           []string `json:"engines"`
	Decoding          int      `json:"decoding"`
	Encoding          int      `json:"encoding"`
	Processing        int      `json:"processing"`
	DecodeTasksPerSec float64  `json:"decodeTasksPerSec"`
}

type Lan struct {
	Up        bool   `json:"up"`
	SpeedMbps int    `json:"speedMbps"`
	Iface     string `json:"iface"`
}

// ResourceSnapshot is the full telemetry frame the System Health page consumes.
type ResourceSnapshot struct {
	Status    SystemStatus `json:"status"`
	UptimeSec int64        `json:"uptimeSec"`
	Lan       Lan          `json:"lan"`
	Load1     float64      `json:"load1"`
	Load5     float64      `json:"load5"`
	Load15    float64      `json:"load15"`
	Cpu       CpuInfo      `json:"cpu"`
	CpuTempC  int          `json:"cpuTempC"`
	Mem       MemBreakdown `json:"mem"`
	Net       []NetIface   `json:"net"`
	Processes []ProcInfo   `json:"processes"`
	// Gpu and Npu are absent on hosts that expose no load counter for them.
	Gpu *Accel `json:"gpu"`
	Npu *Accel `json:"npu"`
	// Vpu is absent on hosts without a hardware video engine.
	Vpu *Vpu `json:"vpu"`
}
