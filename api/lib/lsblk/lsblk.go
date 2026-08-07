// api/lib/lsblk/lsblk.go - the ONLY place the lsblk CLI is named. Read-only and
// unprivileged: lsblk reads identity (serial, WWN, model) from the udev database.
package lsblk

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Device is one whole block device.
type Device struct {
	Name       string // kernel name, e.g. "sda"
	Type       string // "disk", "loop", "rom", ...
	Tran       string // "usb", "sata", "nvme", "" when unknown
	Model      string
	Serial     string
	WWN        string
	SizeBytes  int64
	Rotational bool
}

// Disks lists whole devices (no partitions).
func Disks(ctx context.Context) ([]Device, error) {
	out, err := exec.CommandContext(ctx, "lsblk", "-J", "-d", "-b",
		"-o", "NAME,TYPE,TRAN,MODEL,SERIAL,WWN,SIZE,ROTA").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	return Parse(out)
}

// Parse decodes `lsblk -J -d -b` output. util-linux versions disagree on JSON
// types (size as number or string, rota as bool or "0"/"1"), so those two
// fields are decoded loosely.
func Parse(b []byte) ([]Device, error) {
	var raw struct {
		BlockDevices []struct {
			Name   string          `json:"name"`
			Type   string          `json:"type"`
			Tran   *string         `json:"tran"`
			Model  *string         `json:"model"`
			Serial *string         `json:"serial"`
			WWN    *string         `json:"wwn"`
			Size   json.RawMessage `json:"size"`
			Rota   json.RawMessage `json:"rota"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("lsblk parse: %w", err)
	}
	out := make([]Device, 0, len(raw.BlockDevices))
	for _, d := range raw.BlockDevices {
		out = append(out, Device{
			Name:       d.Name,
			Type:       d.Type,
			Tran:       str(d.Tran),
			Model:      str(d.Model),
			Serial:     str(d.Serial),
			WWN:        str(d.WWN),
			SizeBytes:  looseInt(d.Size),
			Rotational: looseBool(d.Rota),
		})
	}
	return out, nil
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func looseInt(r json.RawMessage) int64 {
	s := strings.Trim(strings.TrimSpace(string(r)), `"`)
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func looseBool(r json.RawMessage) bool {
	s := strings.Trim(strings.TrimSpace(string(r)), `"`)
	return s == "true" || s == "1"
}
