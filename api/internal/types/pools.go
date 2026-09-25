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
