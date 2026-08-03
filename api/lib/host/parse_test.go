// api/lib/host/parse_test.go
package host

import (
	"reflect"
	"testing"

	"cortex/api/internal/types"
)

func TestParseStat(t *testing.T) {
	text := "cpu  100 0 100 800 0 0 0 0 0 0\n" +
		"cpu0 50 0 50 400 0 0 0\n" +
		"cpu1 50 0 50 400 0 0 0\n" +
		"intr 12345\n"
	got := ParseStat(text)
	// overall: total = 100+0+100+800 = 1000, idle = idle(800)+iowait(0) = 800.
	if got.Overall.Total != 1000 || got.Overall.Idle != 800 {
		t.Fatalf("overall = %+v, want total 1000 idle 800", got.Overall)
	}
	if len(got.Cores) != 2 {
		t.Fatalf("want 2 cores, got %d", len(got.Cores))
	}
	if got.Cores[0].Total != 500 || got.Cores[0].Idle != 400 {
		t.Fatalf("core0 = %+v, want total 500 idle 400", got.Cores[0])
	}
}

func TestParseMeminfo(t *testing.T) {
	text := "MemTotal:       8000000 kB\n" +
		"MemFree:        1000000 kB\n" +
		"Buffers:         200000 kB\n" +
		"Cached:         1500000 kB\n" +
		"SReclaimable:    300000 kB\n"
	m := ParseMeminfo(text)
	if m.TotalBytes != 8000000*1024 {
		t.Fatalf("total = %d", m.TotalBytes)
	}
	if m.CacheBytes != (1500000+300000)*1024 {
		t.Fatalf("cache = %d, want cached+reclaimable", m.CacheBytes)
	}
	// used = total - free - buffers - cache = 8000000 - 1000000 - 200000 - 1800000
	wantUsed := int64(5000000) * 1024
	if m.UsedBytes != wantUsed {
		t.Fatalf("used = %d, want %d", m.UsedBytes, wantUsed)
	}
}

func TestParseMeminfoClampsNegativeUsed(t *testing.T) {
	// Pathological input where free+cache exceeds total must not go negative.
	m := ParseMeminfo("MemTotal: 100 kB\nMemFree: 200 kB\n")
	if m.UsedBytes != 0 {
		t.Fatalf("used = %d, want 0 (clamped)", m.UsedBytes)
	}
}

func TestParseUptimeAndLoad(t *testing.T) {
	if got := ParseUptime("1512300.42 1400000.0"); got != 1512300 {
		t.Fatalf("uptime = %d, want 1512300", got)
	}
	want := Loadavg{One: 0.57, Five: 0.42, Fifteen: 0.38}
	if got := ParseLoadavg("0.57 0.42 0.38 1/234 5678"); got != want {
		t.Fatalf("load = %+v, want %+v", got, want)
	}
	if got := ParseLoadavg(""); got != (Loadavg{}) {
		t.Fatalf("empty load = %+v, want zero", got)
	}
}

func TestParseNetDevSkipsLoopback(t *testing.T) {
	text := "Inter-|   Receive                    |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets\n" +
		"    lo:  1000     10    0    0    0     0          0         0     1000     10\n" +
		"  end0: 900000    50    0    0    0     0          0         0   200000     40\n"
	m := ParseNetDev(text)
	if _, ok := m["lo"]; ok {
		t.Fatal("loopback must be skipped")
	}
	e := m["end0"]
	if e.RxBytes != 900000 || e.TxBytes != 200000 {
		t.Fatalf("end0 = %+v, want rx 900000 tx 200000", e)
	}
}

func TestParseTemp(t *testing.T) {
	if got := ParseTemp("48200"); got != 48 {
		t.Fatalf("temp = %d, want 48", got)
	}
	if got := ParseTemp(""); got != 0 {
		t.Fatalf("empty temp = %d, want 0", got)
	}
}

func TestParseProcStats(t *testing.T) {
	// Real /proc/<pid>/stat shapes: a plain name, a name with a space and a
	// parenthesis, and a kernel thread (ppid 2). Fields after the name:
	// state ppid pgrp session tty tpgid flags minflt cminflt majflt cmajflt
	// utime stime cutime cstime priority nice threads itreal starttime vsize rss
	cases := []struct {
		given    string
		text     string
		wantPage int64
		want     []ProcStat
	}{
		{
			given: "a page size and three processes",
			text: "16384\n" +
				"412 (smbd) S 1 412 412 0 -1 4194560 100 0 0 0 600 150 0 0 20 0 1 0 900 1000 2200 0\n" +
				"77 (Web (Content)) R 60 77 77 0 -1 0 0 0 0 0 10 5 0 0 20 0 1 0 900 1000 300 0\n" +
				"15 (kworker/0:2) I 2 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 5 0 0 0",
			wantPage: 16384,
			want: []ProcStat{
				{Pid: 412, Ppid: 1, Name: "smbd", Ticks: 750, RssPages: 2200},
				{Pid: 77, Ppid: 60, Name: "Web (Content)", Ticks: 15, RssPages: 300},
				{Pid: 15, Ppid: 2, Name: "kworker/0:2", Ticks: 0, RssPages: 0},
			},
		},
		{
			given:    "no page size line and a truncated row",
			text:     "9 (short) S 1 2 3",
			wantPage: 4096,
			want:     nil,
		},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN parsed -> THEN processes", func(t *testing.T) {
			page, got := ParseProcStats(tc.text)
			if page != tc.wantPage || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("page %d procs %+v, want %d %+v", page, got, tc.wantPage, tc.want)
			}
		})
	}
}

func TestParseLan(t *testing.T) {
	got := ParseLan("end0\nup\n1000\n")
	if got.Iface != "end0" || !got.Up || got.SpeedMbps != 1000 {
		t.Fatalf("lan = %+v", got)
	}
	// A down iface with kernel's -1 "unknown speed" reports 0, not negative.
	down := ParseLan("end0\ndown\n-1\n")
	if down.Up || down.SpeedMbps != 0 {
		t.Fatalf("down lan = %+v", down)
	}
}

func TestParseAccelVpu(t *testing.T) {
	// The Orange Pi 5 while Jellyfin transcodes with RKMPP: one decode and one
	// encode session open, two decoder cores counting tasks.
	busy := "gpu 0@1000000000Hz\n" +
		"vpu-engine av1d\nvpu-engine iep\nvpu-engine jpegd\nvpu-engine jpege-core0\n" +
		"vpu-engine rkvdec-core0\nvpu-engine rkvdec-core1\nvpu-engine rkvenc-core0\nvpu-engine vdpu\nvpu-engine vepu\n" +
		"vpu-session fdc38100.rkvdec-core\nvpu-session fdbd0000.rkvenc-core\n" +
		"vpu-tasks rkvdec-core0 33034\nvpu-tasks rkvdec-core1 10\n"
	all := []string{"av1d", "iep", "jpegd", "jpege-core0", "rkvdec-core0", "rkvdec-core1", "rkvenc-core0", "vdpu", "vepu"}
	cases := []struct {
		given, when, then string
		in                string
		vpu               *types.Vpu
		tasks             uint64
	}{
		{"a transcode on the video engine", "parsed", "its engines, one decode and one encode session, the decoder task total",
			busy, &types.Vpu{Engines: all, Decoding: 1, Encoding: 1}, 33044},
		{"an idle video engine", "parsed", "its engines and no sessions",
			"vpu-engine rkvdec-core0\nvpu-engine rkvenc-core0\nvpu-tasks rkvdec-core0 5\n",
			&types.Vpu{Engines: []string{"rkvdec-core0", "rkvenc-core0"}}, 5},
		{"an image-processing and a JPEG session", "parsed", "they count as processing and decoding",
			"vpu-engine iep\nvpu-session fdbb0000.iep\nvpu-session fdb90000.jpegd\n",
			&types.Vpu{Engines: []string{"iep"}, Processing: 1, Decoding: 1}, 0},
		{"a host without a video engine", "parsed", "it is absent",
			"gpu 3@200000000Hz\n", nil, 0},
		{"a garbled task counter", "parsed", "it is ignored",
			"vpu-engine rkvdec-core0\nvpu-tasks rkvdec-core0 lots\n", &types.Vpu{Engines: []string{"rkvdec-core0"}}, 0},
	}
	for _, tc := range cases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			got := ParseAccel(tc.in)
			if !reflect.DeepEqual(got.Vpu, tc.vpu) || got.DecodeTasks != tc.tasks {
				t.Fatalf("vpu = %+v tasks %d, want %+v tasks %d", got.Vpu, got.DecodeTasks, tc.vpu, tc.tasks)
			}
		})
	}
}

func TestParseAccel(t *testing.T) {
	nasOutput := "gpu 37@1000000000Hz\n" +
		"npu NPU load:  Core0: 12%, Core1:  0%, Core2: 99%,\n" +
		"npu-freq 1000000000\n" +
		"gpu-thermal 37000\n" +
		"npu-thermal 38846\n"
	cases := []struct {
		name string
		in   string
		gpu  *types.Accel
		npu  *types.Accel
	}{
		{
			name: "GIVEN the Orange Pi 5 sample: WHEN parsed -> THEN GPU load and clock, NPU per core, both temps",
			in:   nasOutput,
			gpu:  &types.Accel{Pct: 37, Cores: []int{}, FreqMHz: 1000, TempC: 37},
			npu:  &types.Accel{Pct: 37, Cores: []int{12, 0, 99}, FreqMHz: 1000, TempC: 38},
		},
		{
			name: "GIVEN a single-core NPU line: WHEN parsed -> THEN one core and its value as the total",
			in:   "npu NPU load:  42%\n",
			npu:  &types.Accel{Pct: 42, Cores: []int{42}},
		},
		{
			name: "GIVEN a host with no accelerators: WHEN parsed -> THEN both are absent",
			in:   "",
		},
		{
			name: "GIVEN garbage values: WHEN parsed -> THEN the bad source is absent, not zero",
			in:   "gpu busy\nnpu NPU load: n/a\n",
		},
		{
			name: "GIVEN an out-of-range load: WHEN parsed -> THEN it is clamped to 100",
			in:   "gpu 140@200000000Hz\n",
			gpu:  &types.Accel{Pct: 100, Cores: []int{}, FreqMHz: 200},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseAccel(tc.in)
			if !reflect.DeepEqual(got.Gpu, tc.gpu) {
				t.Fatalf("gpu = %+v, want %+v", got.Gpu, tc.gpu)
			}
			if !reflect.DeepEqual(got.Npu, tc.npu) {
				t.Fatalf("npu = %+v, want %+v", got.Npu, tc.npu)
			}
		})
	}
}
