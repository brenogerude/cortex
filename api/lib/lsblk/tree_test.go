package lsblk

import (
	"reflect"
	"testing"
)

func TestParseTree(t *testing.T) {
	in := `{"blockdevices":[{"name":"sdb","path":"/dev/sdb","type":"disk","fstype":null,"label":null,"uuid":null,"mountpoints":[null],
	  "children":[{"name":"sdb1","path":"/dev/sdb1","type":"part","fstype":"btrfs","label":"n300-01_btrfs","uuid":"e4e0","mountpoints":["/mnt/a",null]}]}]}`
	got, err := ParseTree([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []Node{{Name: "sdb", Path: "/dev/sdb", Type: "disk", Children: []Node{
		{Name: "sdb1", Path: "/dev/sdb1", Type: "part", FSType: "btrfs", Label: "n300-01_btrfs", UUID: "e4e0", Mounts: []string{"/mnt/a"}, Children: []Node{}},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if n := len(got[0].Flatten()); n != 2 {
		t.Fatalf("flatten = %d", n)
	}
}
