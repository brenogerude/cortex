// internal/types/cards_test.go
package types

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDriveJSONFieldNames(t *testing.T) {
	b, err := json.Marshal(Drive{Device: "/dev/sda", SizeBytes: 1, TempC: 2, USBSpeedMbps: 3, USBGen: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"device"`, `"sizeBytes"`, `"tempC"`, `"usbSpeedMbps"`, `"usbGen"`, `"reallocatedSectors"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing field %s in %s", want, b)
		}
	}
}

func TestCardSlotOmitsEmptyErr(t *testing.T) {
	b, _ := json.Marshal(CardSlot{LastRun: "t", LastOK: "t"})
	if strings.Contains(string(b), "lastErr") {
		t.Errorf("lastErr should be omitted when empty: %s", b)
	}
}

func TestStateSerializesCardsMap(t *testing.T) {
	s := State{Cards: map[CardId]CardSlot{CardDrives: {LastRun: "t"}}}
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"drives"`) {
		t.Errorf("expected drives key: %s", b)
	}
}
