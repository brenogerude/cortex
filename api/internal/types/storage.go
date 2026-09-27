// internal/types/storage.go - scrub schedules, snapshot targets and mount
// management for the Storage page.
package types

// ScrubSchedule is one pool's automatic scrub, keyed by its mount point.
// Frequency is "weekly" or "monthly"; Hour is the local hour it starts at.
type ScrubSchedule struct {
	Mount     string `json:"mount"`
	Enabled   bool   `json:"enabled"`
	Frequency string `json:"frequency"`
	Hour      int    `json:"hour"`
	NextRun   string `json:"nextRun"` // RFC3339, "" when disabled
}

// ScrubSchedules lists the schedule of every mounted pool (disabled ones too).
type ScrubSchedules struct {
	Schedules []ScrubSchedule `json:"schedules"`
}

// ScrubActionRequest starts, cancels or resumes a scrub on one mount.
type ScrubActionRequest struct {
	Mount  string `json:"mount"`
	Action string `json:"action"` // "start", "cancel", "resume"
}

// SnapshotTarget is a volume a snapshot schedule can point at: a mounted
// pool's top level or one of its subvolumes.
// MountCandidate is one filesystem the mount manager could mount, with the
// reason when it may not (a btrfs pool member, the system disk, mounted...).
type MountCandidate struct {
	Device   string `json:"device"`
	Fstype   string `json:"fstype"`
	Label    string `json:"label"`
	UUID     string `json:"uuid"`
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason"`
}

type MountCandidates struct {
	Candidates []MountCandidate `json:"candidates"`
}

// MountRequest mounts Device at /mnt/<Name>. Persist adds an fstab line.
type MountRequest struct {
	Name    string `json:"name"`
	Device  string `json:"device"`
	Persist bool   `json:"persist"`
}

// UnmountRequest unmounts a path. Confirm is the pool name when the path is a
// btrfs pool (the pool manager's guard applies).
type UnmountRequest struct {
	Path    string `json:"path"`
	Confirm string `json:"confirm"`
}

// StorageResult is the outcome of a mount or scrub action: the commands run,
// in order, and the first failure.
type StorageResult struct {
	Steps []PoolStep `json:"steps"`
	Error string     `json:"error"`
}
