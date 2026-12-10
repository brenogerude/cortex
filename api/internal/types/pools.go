// internal/types/pools.go - btrfs pool management contract (create, add a
// disk, delete). There is deliberately no per-device removal shape.
package types

// PoolCandidate is one physical disk as a possible pool member.
type PoolCandidate struct {
	DiskID    string `json:"diskId"`
	Alias     string `json:"alias"`
	Device    string `json:"device"` // "/dev/sdb"
	SizeBytes int64  `json:"sizeBytes"`
	BayLabel  string `json:"bayLabel"`
	Eligible  bool   `json:"eligible"`
	Reason    string `json:"reason"` // why not eligible, "" when eligible
	// Existing lists what is written on the disk now ("/dev/sdb1: btrfs
	// 'n300-01_btrfs'"). Non-empty means using the disk erases it.
	Existing []string `json:"existing"`
}

type PoolCandidates struct {
	Candidates []PoolCandidate `json:"candidates"`
}

// PoolStep is one command of a plan. Argv is empty for a step that is a file
// edit (the fstab line), described by Note. Output/Error are set after a run.
type PoolStep struct {
	Argv   []string `json:"argv"`
	Note   string   `json:"note"`
	Output string   `json:"output"`
	Error  string   `json:"error"`
	Done   bool     `json:"done"`
	// Optional: a failure is reported as a warning and the run goes on.
	Optional bool `json:"optional,omitempty"`
}

// MountPoolRequest: Recover moves files that were written into the empty
// mount point while the pool was missing into the pool (under
// _recovered-<time>/) instead of refusing to mount over them.
type MountPoolRequest struct {
	Recover bool `json:"recover"`
}

// PoolLockRequest turns a pool's mount point lock on or off.
type PoolLockRequest struct {
	Enabled bool `json:"enabled"`
}

// PoolLocks lists the pools whose mount point lock is on, by UUID.
type PoolLocks struct {
	Locked map[string]bool `json:"locked"`
}

// PoolResult is a plan (dryRun) or what a real run did.
type PoolResult struct {
	DryRun   bool       `json:"dryRun"`
	Confirm  string     `json:"confirm"` // the text a real run must carry
	Steps    []PoolStep `json:"steps"`
	Warnings []string   `json:"warnings"`
	Error    string     `json:"error"`
}

type CreatePoolRequest struct {
	Label   string   `json:"label"`
	Profile string   `json:"profile"` // btrfs "single" | "raid1" | "raid5" | "raid6", or standalone "ext4" | "xfs"
	DiskIDs []string `json:"diskIds"`
	// EraseExistingData is the user's explicit consent to wipe disks that still
	// hold a filesystem or partitions. Without it such disks are refused.
	EraseExistingData bool `json:"eraseExistingData"`
	// ResetPartitionTable deep-wipes every picked disk before formatting, even
	// one that looks blank: all signatures (GPT primary and backup, MBR, RAID
	// and enclosure metadata) are erased and the kernel rereads the table.
	ResetPartitionTable bool   `json:"resetPartitionTable"`
	DryRun              bool   `json:"dryRun"`
	Confirm             string `json:"confirm"`
}

type AddPoolDeviceRequest struct {
	DiskID            string `json:"diskId"`
	Mode              string `json:"mode"` // "extend" | "convert"
	EraseExistingData bool   `json:"eraseExistingData"`
	DryRun            bool   `json:"dryRun"`
	Confirm           string `json:"confirm"`
}

type DeletePoolRequest struct {
	DryRun  bool   `json:"dryRun"`
	Confirm string `json:"confirm"`
}

// Subvolume is one btrfs subvolume (or snapshot) of a mounted pool. Rel is
// its path from the pool's top level; Path is where it shows on disk. A
// snapshot has a ParentUUID (the subvolume it was taken from).
type Subvolume struct {
	ID         int    `json:"id"`
	Rel        string `json:"rel"`
	Path       string `json:"path"`
	Parent     int    `json:"parent"`
	Gen        int    `json:"gen"`
	UUID       string `json:"uuid"`
	ParentUUID string `json:"parentUuid"`
	Snapshot   bool   `json:"snapshot"`
	ReadOnly   bool   `json:"readOnly"`
	Default    bool   `json:"default"`
}

// PoolSubvolumes lists a mounted pool's subvolumes, snapshots included.
type PoolSubvolumes struct {
	Mount      string      `json:"mount"`
	Subvolumes []Subvolume `json:"subvolumes"`
}

// SubvolumeRequest acts on one subvolume, by its path from the pool's top
// level. Create makes Rel; Snapshot copies Rel to Target (read-only when
// ReadOnly); SetReadOnly flips the flag; Delete needs Confirm = Rel.
type SubvolumeRequest struct {
	Rel      string `json:"rel"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
	Confirm  string `json:"confirm"`
}

// PoolDevice is one member of a mounted pool as btrfs sees it now.
// DiskBytes is the size of the block device under it (0 unknown): more than
// SizeBytes means the member can grow. DevID 0 is a replace target.
type PoolDevice struct {
	DevID     int          `json:"devId"`
	Path      string       `json:"path"` // "" when missing
	SizeBytes int64        `json:"sizeBytes"`
	UsedBytes int64        `json:"usedBytes"`
	DiskBytes int64        `json:"diskBytes"`
	Missing   bool         `json:"missing"`
	Errors    DeviceErrors `json:"errors"`
	// Removing is true while a detached `device remove` of this member runs;
	// RemoveError is the tail of the last failed one.
	Removing    bool   `json:"removing"`
	RemoveError string `json:"removeError"`
}

// PoolReplace is the pool's replace state: running with progress, or the
// last outcome as btrfs words it.
type PoolReplace struct {
	Running bool    `json:"running"`
	Percent float64 `json:"percent"`
	Detail  string  `json:"detail"`
}

type PoolDevices struct {
	Mount   string       `json:"mount"`
	Profile string       `json:"profile"` // "raid5", "" unknown
	Devices []PoolDevice `json:"devices"`
	Replace PoolReplace  `json:"replace"`
}

// PoolDeviceRequest targets one member by devid. DiskID names the new disk
// for a replace; DryRun returns the plan only.
type PoolDeviceRequest struct {
	DevID             int    `json:"devId"`
	DiskID            string `json:"diskId"`
	EraseExistingData bool   `json:"eraseExistingData"`
	DryRun            bool   `json:"dryRun"`
	Confirm           string `json:"confirm"`
}

// PoolBalance is a mounted pool's balance state and the block-group profiles
// in use, with the profiles it may convert to at its disk count.
type PoolBalance struct {
	Mount   string `json:"mount"`
	Devices int    `json:"devices"`
	Running bool   `json:"running"` // running or paused
	Paused  bool   `json:"paused"`
	Done    int    `json:"done"`  // chunks balanced
	Total   int    `json:"total"` // about this many
	Left    int    `json:"left"`  // percent left, -1 unknown
	Detail  string `json:"detail"`
	// Profiles in use per kind, lowercase; two during an interrupted convert.
	Data     []string `json:"data"`
	Metadata []string `json:"metadata"`
	System   []string `json:"system"`
	// Profiles a convert may target with this many disks.
	DataTargets     []string `json:"dataTargets"`
	MetadataTargets []string `json:"metadataTargets"`
}

// BalanceRequest starts a balance. Kind is "compact" (chunks at most Usage
// percent full), "full" (every chunk, same profiles) or "convert" (Data
// and/or Metadata to a new profile; "" leaves that kind alone).
type BalanceRequest struct {
	Kind     string `json:"kind"`
	Usage    int    `json:"usage"`
	Data     string `json:"data"`
	Metadata string `json:"metadata"`
	DryRun   bool   `json:"dryRun"`
	Confirm  string `json:"confirm"`
}
