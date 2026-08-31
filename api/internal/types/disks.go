// internal/types/disks.go
package types

// CardDisks is the disk registry card: every physical disk ever seen, joined
// with what is attached right now.
const CardDisks CardId = "disks"

// DiskEntry is one physical disk as the registry knows it. ID is a short,
// stable handle derived from the disk's identity (WWN, else model+serial), so it
// survives reboots, port moves and kernel renames (sda -> sdc). Device is the
// current kernel node and is display-only.
type DiskEntry struct {
	ID         string   `json:"id"`
	Identity   string   `json:"identity"`
	Alias      string   `json:"alias"`
	Notes      string   `json:"notes"`
	Tags       []string `json:"tags"`
	BayNo      int      `json:"bayNo"` // 0 = not in a bay
	BayLabel   string   `json:"bayLabel"`
	Present    bool     `json:"present"`
	Duplicate  bool     `json:"duplicate"` // identity shared with another attached disk
	Device     string   `json:"device"`    // "/dev/sda" while present, else ""
	Model      string   `json:"model"`
	Serial     string   `json:"serial"`
	WWN        string   `json:"wwn"`
	SizeBytes  int64    `json:"sizeBytes"`
	Bus        string   `json:"bus"`
	LinkMbps   int      `json:"linkMbps"`
	Rotational bool     `json:"rotational"`
	ByPath     string   `json:"byPath"` // /dev/disk/by-path token, the physical port
	Mounts     []string `json:"mounts"`
	ByID       []string `json:"byId"` // /dev/disk/by-id names of the whole disk
	FirstSeen  string   `json:"firstSeen"`
	LastSeen   string   `json:"lastSeen"`
	// Link and Health are live facts: zero values while the disk is detached.
	Link       DiskLink       `json:"link"`
	Health     DiskHealth     `json:"health"`
	Power      DiskPower      `json:"power"`
	LinkErrors DiskLinkErrors `json:"linkErrors"`
	SataCap    DiskSataCap    `json:"sataCap"`
	CmdTimeout DiskCmdTimeout `json:"cmdTimeout"`
}

// DiskCmdTimeout is how long the kernel waits for one command to this disk
// before it aborts and resets it (/sys/block/<disk>/device/timeout, 30 s by
// default). An SMR drive can stall longer than that while it rewrites its
// cache zone; behind a USB bridge the abort and reset that follow can hang
// the bridge and drop the disk. Cortex stores the choice per disk and puts
// it back every time the disk appears.
type DiskCmdTimeout struct {
	Chosen  int    `json:"chosen"`  // seconds; 0 = not managed by Cortex
	Current int    `json:"current"` // what the kernel uses now; 0 when unknown or detached
	Error   string `json:"error"`   // the last failed attempt to apply it
}

// DiskSataCap is the SATA link speed cap Cortex set on a Seagate drive with
// openSeaChest (--phySpeed). The cap is stored by the drive itself, so it
// follows the drive to any bay or machine; it takes effect when the drive
// next negotiates its link (power-cycle the bay). Limit is "none", "3.0" or
// "1.5" (Gb/s); the link actually negotiated is DiskLink.IfSpeed.
type DiskSataCap struct {
	Supported bool   `json:"supported"` // attached Seagate SATA drive
	Tool      bool   `json:"tool"`      // openSeaChest is installed
	Limit     string `json:"limit"`     // last limit Cortex set, "" never
	SetAt     string `json:"setAt"`
	Error     string `json:"error"`
	Output    string `json:"output"` // tail of openSeaChest's output
}

// SataCapRequest sets a drive's link speed cap. Confirm must equal the
// disk's alias: a cap below what the bridge supports can hide the drive.
type SataCapRequest struct {
	Limit   string `json:"limit"`
	Confirm string `json:"confirm"`
}

// DiskLinkErrors tracks SATA link CRC errors (SMART attr 199) against a
// baseline Cortex keeps per disk: the count when the disk was first seen, or
// when the user last marked the link as fixed. Since is the rise above the
// baseline; LastRiseAt is when the count last went up (RFC3339, "" never).
// A rising count means data is being corrupted on the cable, connector or
// bay between the bridge and the drive: writes fail and the disk may drop.
type DiskLinkErrors struct {
	Tracked    bool   `json:"tracked"` // the disk reports attr 199
	Count      int    `json:"count"`
	Base       int    `json:"base"`
	BaseAt     string `json:"baseAt"`
	Since      int    `json:"since"`
	LastRiseAt string `json:"lastRiseAt"`
}

// DiskPower is the disk's power policy and what the server last did about it.
// Policy and IdleMin are the user's choice (registered disks only; others run
// the always-on default). The rest is live and empty while detached.
type DiskPower struct {
	Policy    string `json:"policy"`    // "always-on" (default), "spindown" or "manual" (bypass: no command sent)
	IdleMin   int    `json:"idleMin"`   // spindown: idle minutes before standby
	Supported bool   `json:"supported"` // attached rotational disk: the policy is applied to it
	State     string `json:"state"`     // hdparm -C: "active/idle", "standby", "sleeping", "" unknown
	Applied   string `json:"applied"`   // command last applied, "" if none yet
	AppliedAt string `json:"appliedAt"`
	Error     string `json:"error"` // why the last apply failed
}

// DiskLink is how the disk is attached, as negotiated right now. Fields that
// the hardware or kernel does not expose stay empty; nothing is inferred.
type DiskLink struct {
	Transport  string `json:"transport"`  // "PCIe", "USB", "SATA", "SAS", "eMMC", "SD", ""
	Standard   string `json:"standard"`   // "PCIe 2.0 x1", "USB 3.2 Gen 1", "eMMC 5.1"
	Speed      string `json:"speed"`      // negotiated: "5.0 GT/s x1", "5000 Mbps"
	MaxSpeed   string `json:"maxSpeed"`   // device maximum: "PCIe 3.0 x4 (8.0 GT/s)"
	Bridge     string `json:"bridge"`     // USB bridge chip: "VIA Labs,Inc. USB3.1 SATA Bridge"
	BridgeID   string `json:"bridgeId"`   // "2109:0715"
	USBVersion string `json:"usbVersion"` // bcdUSB, "3.10"
	Driver     string `json:"driver"`     // "uas", "usb-storage", "nvme"
	USBPort    string `json:"usbPort"`    // USB device path of the bridge, "8-1.4"
	Interface  string `json:"interface"`  // inner disk link: "SATA 3.3" (direct or behind a bridge)
	IfSpeed    string `json:"ifSpeed"`    // inner negotiated speed, "6.0 Gb/s"
	IfMaxSpeed string `json:"ifMaxSpeed"` // inner max speed
	Mode       string `json:"mode"`       // eMMC/SD bus timing, "HS400"
}

// DiskHealth is the SMART summary. Status is "PASSED", "FAILED" or "UNKNOWN";
// Error says why when smartctl could not read the disk.
type DiskHealth struct {
	Status         string `json:"status"`
	Error          string `json:"error"`
	TempC          int    `json:"tempC"`
	PowerOnHours   int    `json:"powerOnHours"`
	Reallocated    int    `json:"reallocated"`    // ATA attr 5
	Pending        int    `json:"pending"`        // ATA attr 197
	CrcErrors      int    `json:"crcErrors"`      // ATA attr 199, lifetime SATA link CRC errors
	CrcTracked     bool   `json:"crcTracked"`     // the disk reports attr 199
	MediaErrors    int    `json:"mediaErrors"`    // NVMe
	PercentUsed    *int   `json:"percentUsed"`    // NVMe endurance used
	AvailableSpare *int   `json:"availableSpare"` // NVMe spare %
	Firmware       string `json:"firmware"`
	RotationRPM    int    `json:"rotationRpm"`
	CheckedAt      string `json:"checkedAt"`
}

// Bay is a named physical slot, bound to the port path a disk in it shows up on.
// Whatever disk appears on that path is the bay's occupant, so a replacement
// disk inherits the bay with no extra step.
type Bay struct {
	No     int    `json:"no"`
	Label  string `json:"label"`
	ByPath string `json:"byPath"`
	DiskID string `json:"diskId"` // current occupant, "" if empty
}

// DisksData is the disks card payload.
type DisksData struct {
	Disks   []DiskEntry `json:"disks"`
	Bays    []Bay       `json:"bays"`
	Bridges []UsbBridge `json:"bridges"`
	Kernel  KernelLog   `json:"kernel"`
}

// UsbBridge is one USB-to-SATA bridge model seen behind the disks (by
// vendor:product ID), with the mode Cortex keeps it in. Mode "auto" leaves
// the kernel's choice (UAS when the bridge offers it); "usb-storage" forces
// the older Bulk-Only driver (the usb-storage "u" quirk), a common fix for
// bridges whose UAS firmware stalls or drops. Cortex stores the choice,
// applies it to the running kernel and re-attaches idle disks; with Boot set
// it also keeps the kernel boot argument, so disks mounted at boot (before
// Cortex starts) come up in the chosen mode too.
type UsbBridge struct {
	ID     string          `json:"id"` // "2109:0715"
	Name   string          `json:"name"`
	Mode   string          `json:"mode"` // "auto" | "usb-storage"
	Ports  []UsbBridgePort `json:"ports"`
	Live   bool            `json:"live"`   // the running kernel has the quirk
	Boot   string          `json:"boot"`   // "set", "not-set", "unsupported" (no boot config Cortex can manage)
	Status string          `json:"status"` // one line: applied, or what is still pending
	Error  string          `json:"error"`
}

// UsbBridgePort is one attached bridge of that model.
type UsbBridgePort struct {
	Port   string `json:"port"`   // "8-1.4"
	Driver string `json:"driver"` // "uas" | "usb-storage"
	DiskID string `json:"diskId"`
	Alias  string `json:"alias"`
	InUse  bool   `json:"inUse"` // a filesystem on the disk is mounted (pool members included)
}

// BridgeModeRequest sets a bridge model's mode.
type BridgeModeRequest struct {
	Mode string `json:"mode"`
}

// DiskPowerRequest spins disks down ("standby") or up ("wake"). DryRun only
// reports what would happen, including the mounted pools that hold a disk.
// Confirm must equal DiskPowerResult.Confirm when such pools exist: they are
// unmounted before any member is spun down.
type DiskPowerRequest struct {
	Action  string `json:"action"`
	DryRun  bool   `json:"dryRun"`
	Confirm string `json:"confirm"`
}

// PoolHold is a mounted pool that holds at least one of the targeted disks.
type PoolHold struct {
	UUID    string   `json:"uuid"`
	Name    string   `json:"name"`
	Mount   string   `json:"mount"`
	Members []string `json:"members"`
}

// DiskPowerStep is one disk's part of a power action.
type DiskPowerStep struct {
	ID     string `json:"id"`
	Alias  string `json:"alias"`
	Device string `json:"device"`
	Done   bool   `json:"done"`
	Error  string `json:"error"`
}

// DiskPowerResult is the plan (dry run) or the outcome of a power action.
type DiskPowerResult struct {
	Action    string          `json:"action"`
	DryRun    bool            `json:"dryRun"`
	Disks     []DiskPowerStep `json:"disks"`
	Pools     []PoolHold      `json:"pools"`   // mounted pools to unmount first
	Confirm   string          `json:"confirm"` // text to type when Pools is not empty
	Unmounted []string        `json:"unmounted"`
	Error     string          `json:"error"`
}
