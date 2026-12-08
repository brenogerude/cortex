package host

import (
	"testing"

	"cortex/api/internal/types"
)

func TestParseSpecs(t *testing.T) {
	testCases := []struct {
		name string
		in   string
		want types.HostSpecs
	}{
		{name: "GIVEN an x86 desktop with an Intel iGPU: WHEN parsed -> THEN model name, DMI product, i915",
			in: "os Debian GNU/Linux 13 (trixie)\nkernel 6.12.48+deb13-amd64\narch x86_64\n" +
				"dmi-vendor To Be Filled By O.E.M.\ndmi-family To Be Filled By O.E.M.\ndmi-product To Be Filled By O.E.M.\nchassis 3\ndmi-board ASRock H310CM-HDV\n" +
				"cpu Intel(R) Core(TM)  i3-8100 CPU @ 3.60GHz\ncore\ncpu Intel(R) Core(TM)  i3-8100 CPU @ 3.60GHz\ncore\ncore\ncore\n" +
				"mem-kb 8000000\ndrm i915\n",
			want: types.HostSpecs{OS: "Debian GNU/Linux 13 (trixie)", Kernel: "6.12.48+deb13-amd64", Arch: "x86_64", Board: "ASRock H310CM-HDV", Form: "desktop",
				CPU: "Intel(R) Core(TM) i3-8100 CPU @ 3.60GHz", Cores: 4, MemBytes: 8192000000, GPU: "Intel graphics (i915)"}},
		{name: "GIVEN an RK3588 board: WHEN parsed -> THEN SoC with core clusters, Mali GPU, NPU, MPP engines, display driver ignored",
			in: "os Ubuntu 24.04 LTS\nkernel 6.1.0-rk3588\narch aarch64\nboard Orange Pi 5\n" +
				"compatible rockchip,rk3588s-orangepi-5 rockchip,rk3588s\n" +
				"core\ncpu-part 0xd05\ncore\ncpu-part 0xd05\ncore\ncpu-part 0xd05\ncore\ncpu-part 0xd05\n" +
				"core\ncpu-part 0xd0b\ncore\ncpu-part 0xd0b\ncore\ncpu-part 0xd0b\ncore\ncpu-part 0xd0b\n" +
				"mem-kb 8000000\ndrm rockchip-drm\ndrm mali\ndrm mali\nnpu rknpu\nvpu rkvdec-core0\nvpu rkvenc-core0\nvpu iep\n",
			want: types.HostSpecs{OS: "Ubuntu 24.04 LTS", Kernel: "6.1.0-rk3588", Arch: "aarch64", Board: "Orange Pi 5", Form: "board",
				CPU: "Rockchip RK3588S (4x Cortex-A76 + 4x Cortex-A55)", Cores: 8, MemBytes: 8192000000,
				GPU: "Arm Mali (mali)", NPU: "Rockchip NPU (rknpu)", VPU: "Rockchip MPP (3 engines)"}},
		{name: "GIVEN a Lenovo ThinkCentre: WHEN parsed -> THEN the family is the board name, vendor in its own case",
			in:   "dmi-vendor LENOVO\ndmi-family ThinkCentre M720s\ndmi-family ThinkCentre M720s\ndmi-product 10SUS1CX1C\nchassis 35\ndmi-board LENOVO 312A\n",
			want: types.HostSpecs{Board: "Lenovo ThinkCentre M720s", Form: "desktop"}},
		{name: "GIVEN a rack server and a laptop chassis type: WHEN parsed -> THEN server, laptop",
			in:   "dmi-product PowerEdge R630\nchassis 23\n",
			want: types.HostSpecs{Board: "PowerEdge R630", Form: "server"}},
		{name: "GIVEN a laptop chassis type: WHEN parsed -> THEN laptop",
			in:   "dmi-product ThinkPad X1\nchassis 10\n",
			want: types.HostSpecs{Board: "ThinkPad X1", Form: "laptop"}},
		{name: "GIVEN an unknown chassis type: WHEN parsed -> THEN no form",
			in:   "dmi-product Box\nchassis 2\n",
			want: types.HostSpecs{Board: "Box"}},
		{name: "GIVEN a PC whose family is a bare version: WHEN parsed -> THEN the product is the board name",
			in:   "dmi-vendor Dell Inc.\ndmi-family 1.0\ndmi-product OptiPlex 7050\n",
			want: types.HostSpecs{Board: "Dell Inc. OptiPlex 7050"}},
		{name: "GIVEN a host with no optional sources: WHEN parsed -> THEN only what it printed",
			in:   "os \nkernel 6.8.0\narch x86_64\n",
			want: types.HostSpecs{Kernel: "6.8.0", Arch: "x86_64"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseSpecs(tc.in); got != tc.want {
				t.Fatalf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
