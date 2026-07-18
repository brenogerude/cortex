// internal/types/cards.go
package types

// Health mirrors the TS Health union.
type Health string

const (
	HealthPass    Health = "PASS"
	HealthFail    Health = "FAIL"
	HealthUnknown Health = "UNKNOWN"
)

type Drive struct {
	Device             string `json:"device"`
	Model              string `json:"model"`
	Serial             string `json:"serial"`
	SizeBytes          int64  `json:"sizeBytes"`
	TempC              int    `json:"tempC"`
	Health             Health `json:"health"`
	ReallocatedSectors int    `json:"reallocatedSectors"`
	PendingSectors     int    `json:"pendingSectors"`
	PowerOnHours       int    `json:"powerOnHours"`
	Bus                string `json:"bus"`
	USBSpeedMbps       int    `json:"usbSpeedMbps"`
	USBGen             string `json:"usbGen"`
}
type DrivesData struct {
	Drives []Drive `json:"drives"`
}

type DeviceErrors struct {
	Read       int `json:"read"`
	Write      int `json:"write"`
	Flush      int `json:"flush"`
	Corruption int `json:"corruption"`
	Generation int `json:"generation"`
}

// Disk is one backing block device of a filesystem, resolved from sysfs
// (read-only, no privilege). Fields degrade to zero/empty when sysfs does not
// expose them - link speed and USB version only exist for USB-attached disks.
type Disk struct {
	Device     string `json:"device"`     // kernel name, e.g. "sda1"
	Parent     string `json:"parent"`     // whole-disk name, e.g. "sda"
	Bus        string `json:"bus"`        // "usb" | "sata" | "nvme" | "scsi" | ""
	LinkMbps   int    `json:"linkMbps"`   // negotiated USB link speed in Mbps, 0 if n/a
	USBVersion string `json:"usbVersion"` // bcdUSB as reported (e.g. "2.10"); "" if not USB
	Rotational bool   `json:"rotational"` // true = spinning HDD, false = SSD/flash
	SizeBytes  int64  `json:"sizeBytes"`  // whole-disk size in bytes
}

type Filesystem struct {
	Mount       string       `json:"mount"`
	UUID        string       `json:"uuid"`
	Label       string       `json:"label"` // "" when the pool has none
	RaidProfile string       `json:"raidProfile"`
	TotalBytes  int64        `json:"totalBytes"`
	UsedBytes   int64        `json:"usedBytes"`
	FreeBytes   int64        `json:"freeBytes"`
	Devices     []string     `json:"devices"`
	Disks       []Disk       `json:"disks"`
	DevErrors   DeviceErrors `json:"devErrors"`
	// BalanceRunning is true while a balance (restripe or convert) runs or is
	// paused; BalanceDetail is btrfs's own progress line.
	BalanceRunning bool   `json:"balanceRunning"`
	BalanceDetail  string `json:"balanceDetail"`
	// BootMount is the options field of the pool's /etc/fstab line ("" when
	// it has none). BootMountStale is true when they differ from Cortex's
	// standard options, the ones that wait long enough for USB disks at boot.
	BootMount      string `json:"bootMount"`
	BootMountStale bool   `json:"bootMountStale"`
}
type FilesystemsData struct {
	Filesystems []Filesystem `json:"filesystems"`
}

type ScrubStatus struct {
	Mount           string `json:"mount"`
	Running         bool   `json:"running"`
	LastStart       string `json:"lastStart"`
	DurationSec     int    `json:"durationSec"`
	ErrorsFound     int    `json:"errorsFound"`
	ErrorsCorrected int    `json:"errorsCorrected"`
	Status          string `json:"status"`        // "running", "finished", "aborted", "interrupted", "" never
	BytesScrubbed   int64  `json:"bytesScrubbed"` // progress of the running (or last) scrub
}
type ScrubData struct {
	Scrubs []ScrubStatus `json:"scrubs"`
}

type Snapshot struct {
	ID   int    `json:"id"`
	Gen  int    `json:"gen"`
	Path string `json:"path"`
}
type SnapshotsData struct {
	Count     int        `json:"count"`
	Snapshots []Snapshot `json:"snapshots"`
}

type MountStatus struct {
	Path     string `json:"path"`
	Expected bool   `json:"expected"`
	Mounted  bool   `json:"mounted"`
	Device   string `json:"device"`
	Fstype   string `json:"fstype"`
	UUID     string `json:"uuid"` // from the fstab source (UUID=...), "" otherwise
}
type MountsData struct {
	Mounts []MountStatus `json:"mounts"`
}

// CardSlot mirrors store.CardSlot: one card's payload plus freshness metadata.
type CardSlot struct {
	Data    any    `json:"data"`
	LastRun string `json:"lastRun"`
	LastOK  string `json:"lastOK"`
	LastErr string `json:"lastErr,omitempty"`
}

// CardId is the string-union of dashboard card identifiers.
type CardId string

const (
	CardDrives      CardId = "drives"
	CardFilesystems CardId = "filesystems"
	CardScrub       CardId = "scrub"
	CardSnapshots   CardId = "snapshots"
	CardMounts      CardId = "mounts"
)

type State struct {
	Cards map[CardId]CardSlot `json:"cards"`
}
