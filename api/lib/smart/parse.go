// api/lib/smart/parse.go - pure parser over `smartctl -j -a` output. No I/O.
// Absent fields degrade to zero values; only malformed JSON is an error.
package smart

import (
	"encoding/json"
	"fmt"
)

// Report is the subset of a SMART report the dashboard shows.
type Report struct {
	Model  string
	Serial string
	// WWN is the drive's World Wide Name as lsblk prints it ("0x5000039b58d2330e"),
	// "" when the drive reports none.
	WWN          string
	SizeBytes    int64
	Healthy      *bool // nil when the device reports no overall verdict
	TempC        int
	PowerOnHours int
	Reallocated  int // ATA attr 5
	Pending      int // ATA attr 197
	// CRCErrors is ATA attr 199 (UDMA_CRC_Error_Count): transfers the SATA
	// link corrupted between the controller or USB bridge and the drive. It
	// never resets; a count that rises means a bad cable, connector or bay.
	CRCErrors int
	HasCRC    bool // attr 199 is in the report

	Firmware     string
	RotationRPM  int    // 0 = SSD or not reported
	Protocol     string // "ATA", "NVMe", "SCSI"
	SataVersion  string // "SATA 3.3"; "" when not a SATA device
	SataSpeedCur string // negotiated, "6.0 Gb/s"
	SataSpeedMax string
	MediaErrors  int  // NVMe
	PercentUsed  *int // NVMe endurance used; nil when not reported
	SpareAvail   *int // NVMe available spare %; nil when not reported
}

type rawReport struct {
	ModelName    string `json:"model_name"`
	Firmware     string `json:"firmware_version"`
	RotationRate int    `json:"rotation_rate"`
	Device       struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	SataVersion struct {
		String string `json:"string"`
	} `json:"sata_version"`
	InterfaceSpeed struct {
		Max struct {
			String string `json:"string"`
		} `json:"max"`
		Current struct {
			String string `json:"string"`
		} `json:"current"`
	} `json:"interface_speed"`
	SerialNumber string `json:"serial_number"`
	WWN          *struct {
		NAA uint64 `json:"naa"`
		OUI uint64 `json:"oui"`
		ID  uint64 `json:"id"`
	} `json:"wwn"`
	UserCapacity struct {
		Bytes int64 `json:"bytes"`
	} `json:"user_capacity"`
	SmartStatus *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours int `json:"hours"`
	} `json:"power_on_time"`
	ATA struct {
		Table []struct {
			ID  int `json:"id"`
			Raw struct {
				Value int `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	NVMe *struct {
		Temperature    int  `json:"temperature"`
		PowerOnHours   int  `json:"power_on_hours"`
		MediaErrors    int  `json:"media_errors"`
		PercentageUsed *int `json:"percentage_used"`
		AvailableSpare *int `json:"available_spare"`
	} `json:"nvme_smart_health_information_log"`
}

// Parse decodes one smartctl JSON document.
func Parse(b []byte) (Report, error) {
	var raw rawReport
	if err := json.Unmarshal(b, &raw); err != nil {
		return Report{}, fmt.Errorf("smart parse: %w", err)
	}
	r := Report{
		Model:        raw.ModelName,
		Serial:       raw.SerialNumber,
		WWN:          wwnOf(raw.WWN),
		SizeBytes:    raw.UserCapacity.Bytes,
		TempC:        raw.Temperature.Current,
		PowerOnHours: raw.PowerOnTime.Hours,
		Firmware:     raw.Firmware,
		RotationRPM:  raw.RotationRate,
		Protocol:     raw.Device.Protocol,
		SataVersion:  raw.SataVersion.String,
		SataSpeedCur: raw.InterfaceSpeed.Current.String,
		SataSpeedMax: raw.InterfaceSpeed.Max.String,
	}
	if raw.SmartStatus != nil {
		passed := raw.SmartStatus.Passed
		r.Healthy = &passed
	}
	for _, a := range raw.ATA.Table {
		switch a.ID {
		case 5:
			r.Reallocated = a.Raw.Value
		case 197:
			r.Pending = a.Raw.Value
		case 199:
			r.CRCErrors, r.HasCRC = a.Raw.Value, true
		}
	}
	// NVMe has no ATA table; its health log carries the same facts, and media
	// errors are the closest analogue to reallocated sectors.
	if raw.NVMe != nil {
		if r.TempC == 0 {
			r.TempC = raw.NVMe.Temperature
		}
		if r.PowerOnHours == 0 {
			r.PowerOnHours = raw.NVMe.PowerOnHours
		}
		r.Reallocated = raw.NVMe.MediaErrors
		r.MediaErrors = raw.NVMe.MediaErrors
		r.PercentUsed = raw.NVMe.PercentageUsed
		r.SpareAvail = raw.NVMe.AvailableSpare
	}
	return r, nil
}

// wwnOf packs smartctl's WWN parts (NAA 4 bits, OUI 24 bits, ID 36 bits) into
// the 64-bit form lsblk and udev print.
func wwnOf(w *struct {
	NAA uint64 `json:"naa"`
	OUI uint64 `json:"oui"`
	ID  uint64 `json:"id"`
}) string {
	if w == nil || (w.NAA == 0 && w.OUI == 0 && w.ID == 0) {
		return ""
	}
	return fmt.Sprintf("0x%016x", w.NAA<<60|w.OUI<<36|w.ID)
}
