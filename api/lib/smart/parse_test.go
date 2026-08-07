// api/lib/smart/parse_test.go
package smart

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    Report
		healthy string // "pass" | "fail" | "nil"
		used    *int
		spare   *int
		wantErr bool
	}{
		{
			name: "ata behind usb bridge",
			in: `{"model_name":"TOSHIBA HDWG460","serial_number":"X9A0","user_capacity":{"bytes":6001175126016},
			      "smart_status":{"passed":true},"temperature":{"current":38},"power_on_time":{"hours":4210},
			      "ata_smart_attributes":{"table":[{"id":5,"raw":{"value":8}},{"id":197,"raw":{"value":1}},{"id":9,"raw":{"value":4210}}]}}`,
			want:    Report{Model: "TOSHIBA HDWG460", Serial: "X9A0", SizeBytes: 6001175126016, TempC: 38, PowerOnHours: 4210, Reallocated: 8, Pending: 1},
			healthy: "pass",
		},
		{
			name: "hardware raid enclosure: no temp, no attributes",
			in: `{"model_name":"H/W RAID1","serial_number":"5Y4Z","user_capacity":{"bytes":6001109499904},
			      "smart_status":{"passed":true}}`,
			want:    Report{Model: "H/W RAID1", Serial: "5Y4Z", SizeBytes: 6001109499904},
			healthy: "pass",
		},
		{
			name: "nvme health log",
			in: `{"model_name":"BC711","serial_number":"FJA7","user_capacity":{"bytes":128035676160},
			      "smart_status":{"passed":false},
			      "nvme_smart_health_information_log":{"temperature":41,"power_on_hours":900,"media_errors":2}}`,
			want:    Report{Model: "BC711", Serial: "FJA7", SizeBytes: 128035676160, TempC: 41, PowerOnHours: 900, Reallocated: 2, MediaErrors: 2},
			healthy: "fail",
		},
		{
			name: "sata link, firmware and rotation behind a usb bridge",
			in: `{"model_name":"TOSHIBA HDWG460","device":{"protocol":"ATA"},"firmware_version":"0601","rotation_rate":7200,
			      "sata_version":{"string":"SATA 3.3","value":511},
			      "interface_speed":{"max":{"string":"6.0 Gb/s"},"current":{"string":"3.0 Gb/s"}}}`,
			want: Report{Model: "TOSHIBA HDWG460", Protocol: "ATA", Firmware: "0601", RotationRPM: 7200,
				SataVersion: "SATA 3.3", SataSpeedCur: "3.0 Gb/s", SataSpeedMax: "6.0 Gb/s"},
			healthy: "nil",
		},
		{
			name: "nvme endurance and spare",
			in: `{"model_name":"BC711","device":{"protocol":"NVMe"},
			      "nvme_smart_health_information_log":{"percentage_used":36,"available_spare":100}}`,
			want:    Report{Model: "BC711", Protocol: "NVMe"},
			used:    ptr(36),
			spare:   ptr(100),
			healthy: "nil",
		},
		{
			name:    "no verdict",
			in:      `{"model_name":"X"}`,
			want:    Report{Model: "X"},
			healthy: "nil",
		},
		{name: "malformed", in: `{`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse([]byte(tc.in))
			if tc.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			h := got.Healthy
			got.Healthy = nil
			if !eqInt(got.PercentUsed, tc.used) || !eqInt(got.SpareAvail, tc.spare) {
				t.Fatalf("used/spare = %v/%v, want %v/%v", got.PercentUsed, got.SpareAvail, tc.used, tc.spare)
			}
			got.PercentUsed, got.SpareAvail = nil, nil
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			switch tc.healthy {
			case "nil":
				if h != nil {
					t.Fatalf("healthy = %v, want nil", *h)
				}
			case "pass", "fail":
				if h == nil || *h != (tc.healthy == "pass") {
					t.Fatalf("healthy = %v, want %s", h, tc.healthy)
				}
			}
		})
	}
}

func ptr(v int) *int { return &v }

func eqInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestParseWWN(t *testing.T) {
	cases := []struct{ in, want string }{
		// D3 on the NAS: lsblk says 0x5000039b58d2330e.
		{`{"serial_number":"Z1E0A046FR1H","wwn":{"naa":5,"oui":57,"id":48734810894}}`, "0x5000039b58d2330e"},
		{`{"serial_number":"X"}`, ""},
	}
	for _, c := range cases {
		r, err := Parse([]byte(c.in))
		if err != nil || r.WWN != c.want {
			t.Errorf("%s: %q %v, want %q", c.in, r.WWN, err, c.want)
		}
	}
}
