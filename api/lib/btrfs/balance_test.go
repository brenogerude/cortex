package btrfs

import (
	"reflect"
	"testing"
)

func TestParseBalanceStatus(t *testing.T) {
	testCases := []struct {
		given, when, then string
		text              string
		want              BalanceStatus
	}{
		{"a running balance", "status is parsed", "progress is read",
			"Balance on '/mnt/t' is running\n3 out of about 10 chunks balanced (4 considered),  70% left\n",
			BalanceStatus{Running: true, Done: 3, Total: 10, Left: 70, Detail: "3 out of about 10 chunks balanced (4 considered),  70% left"}},
		{"a paused balance", "status is parsed", "it is running and paused",
			"Balance on '/mnt/t' is paused\n5 out of about 10 chunks balanced (6 considered),  50% left\n",
			BalanceStatus{Running: true, Paused: true, Done: 5, Total: 10, Left: 50, Detail: "5 out of about 10 chunks balanced (6 considered),  50% left"}},
		{"no balance", "status is parsed", "it is idle with unknown progress", "No balance found on '/mnt/t'\n", BalanceStatus{Left: -1}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if got := ParseBalanceStatus(tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestParseDF(t *testing.T) {
	testCases := []struct {
		given, when, then string
		text              string
		want              Profiles
	}{
		{"a raid5 pool", "df is parsed", "each kind has its profile",
			"Data, RAID5: total=10.00GiB, used=8.00GiB\nSystem, RAID1: total=32.00MiB, used=16.00KiB\nMetadata, RAID1: total=1.00GiB, used=500.00MiB\nGlobalReserve, single: total=16.00MiB, used=0.00B\n",
			Profiles{Data: []string{"raid5"}, Metadata: []string{"raid1"}, System: []string{"raid1"}}},
		{"an interrupted convert", "df is parsed", "data lists both profiles",
			"Data, RAID5: total=6.00GiB, used=5.00GiB\nData, RAID6: total=4.00GiB, used=3.00GiB\nMetadata, RAID1C3: total=1.00GiB, used=1.00MiB\n",
			Profiles{Data: []string{"raid5", "raid6"}, Metadata: []string{"raid1c3"}}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if got := ParseDF(tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestBalanceArgv(t *testing.T) {
	testCases := []struct {
		given, when, then string
		got, want         []string
	}{
		{"a usage threshold", "a compact is built", "data and metadata share it", BalanceUsageArgv("/m", 25), []string{"btrfs", "balance", "start", "--bg", "-dusage=25", "-musage=25", "/m"}},
		{"both targets", "a convert is built", "both convert softly", BalanceConvertArgv("/m", "raid6", "raid1c3"), []string{"btrfs", "balance", "start", "--bg", "-dconvert=raid6,soft", "-mconvert=raid1c3,soft", "/m"}},
		{"a metadata target only", "a convert is built", "data is left alone", BalanceConvertArgv("/m", "", "raid1c3"), []string{"btrfs", "balance", "start", "--bg", "-mconvert=raid1c3,soft", "/m"}},
	}
	for _, tc := range testCases {
		t.Run("GIVEN "+tc.given+": WHEN "+tc.when+" -> THEN "+tc.then, func(t *testing.T) {
			if !reflect.DeepEqual(tc.got, tc.want) {
				t.Fatalf("got %v", tc.got)
			}
		})
	}
}
