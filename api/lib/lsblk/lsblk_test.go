// api/lib/lsblk/lsblk_test.go
package lsblk

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []Device
	}{
		{
			name: "new util-linux: numeric size, bool rota, null fields",
			in: `{"blockdevices":[
			  {"name":"sda","type":"disk","tran":"usb","model":"TOSHIBA HDWG460","serial":"X9A0","wwn":"0x5000039","size":6001175126016,"rota":true},
			  {"name":"loop1","type":"loop","tran":null,"model":null,"serial":null,"wwn":null,"size":72351744,"rota":false}]}`,
			want: []Device{
				{Name: "sda", Type: "disk", Tran: "usb", Model: "TOSHIBA HDWG460", Serial: "X9A0", WWN: "0x5000039", SizeBytes: 6001175126016, Rotational: true},
				{Name: "loop1", Type: "loop", SizeBytes: 72351744},
			},
		},
		{
			name: "old util-linux: string size and rota, padded model",
			in:   `{"blockdevices":[{"name":"sdb","type":"disk","tran":"sata","model":"ST5000DM000  ","serial":"Z1","wwn":null,"size":"5000981078016","rota":"1"}]}`,
			want: []Device{{Name: "sdb", Type: "disk", Tran: "sata", Model: "ST5000DM000", Serial: "Z1", SizeBytes: 5000981078016, Rotational: true}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v", got)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("[%d] got %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
	if _, err := Parse([]byte("{")); err == nil {
		t.Fatal("malformed JSON must error")
	}
}
