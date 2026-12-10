// internal/types/storage.go - scrub schedules, snapshot policies and mount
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

// SnapshotPolicy snapshots one subvolume on its own schedule: every Every
// Unit ("hours", "days", "weeks", "months"), at Hour for day-based units, and
// keeps the newest Keep snapshots it made. Path is the subvolume (a pool's top
// level or a folder that is a subvolume); Mount is the pool it lives on and
// is filled in by the server. Snapshots land read-only in
// <Mount>/.snapshots/<ID>/<local time>.
type SnapshotPolicy struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Mount   string `json:"mount"`
	Enabled bool   `json:"enabled"`
	Every   int    `json:"every"`
	Unit    string `json:"unit"`
	Hour    int    `json:"hour"`
	Keep    int    `json:"keep"`
	// Filled in on read: the snapshots this policy holds now, the newest
	// one's time (RFC3339, "" when none) and the next run ("" when off).
	Count   int    `json:"count"`
	LastRun string `json:"lastRun"`
	NextRun string `json:"nextRun"`
	// Subvolume is false when Path is a plain folder (it must be converted
	// before it can be snapshotted) or no longer exists (Missing).
	Subvolume bool `json:"subvolume"`
	Missing   bool `json:"missing"`
}

// SnapshotRoot is a mounted btrfs pool a policy path can live on.
type SnapshotRoot struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// SnapshotPolicies is every policy plus the pools a new one can point at.
type SnapshotPolicies struct {
	Policies []SnapshotPolicy `json:"policies"`
	Roots    []SnapshotRoot   `json:"roots"`
}

// SnapshotPathInfo says whether a path can be snapshotted as is.
type SnapshotPathInfo struct {
	Path      string `json:"path"`
	Mount     string `json:"mount"`
	Subvolume bool   `json:"subvolume"`
	Reason    string `json:"reason"` // why it cannot be used, "" when it can
}

// Leftover is the original folder a conversion kept aside
// (<name>.before-subvolume) beside the subvolume that replaced it.
type Leftover struct {
	Path        string `json:"path"`        // the kept original
	Subvolume   string `json:"subvolume"`   // the subvolume that took its place
	SubvolumeOK bool   `json:"subvolumeOk"` // that path exists and is a subvolume
	Removing    bool   `json:"removing"`    // a removal is running in the background
	RemoveError string `json:"removeError"` // the last removal failed
}

// Leftovers lists the kept originals of one pool.
type Leftovers struct {
	Mount     string     `json:"mount"`
	Leftovers []Leftover `json:"leftovers"`
}

// LeftoverCompare sets a kept original beside its subvolume: items are files
// and folders, bytes their logical size (shared blocks counted on both sides).
type LeftoverCompare struct {
	Path      string `json:"path"`
	Subvolume string `json:"subvolume"`
	Items     int64  `json:"items"`
	Bytes     int64  `json:"bytes"`
	SubItems  int64  `json:"subItems"`
	SubBytes  int64  `json:"subBytes"`
	Match     bool   `json:"match"`
}

// LeftoverRemoveRequest removes a kept original; Confirm is its folder name.
type LeftoverRemoveRequest struct {
	Path    string `json:"path"`
	Confirm string `json:"confirm"`
}

// SnapshotEntry is one item in a snapshot folder. Kind is "dir", "file",
// "link" or "other"; Size is 0 for anything but a file.
type SnapshotEntry struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"` // RFC3339
}

// SnapshotBrowse is one folder of a read-only snapshot. Origin is the live
// subvolume the snapshot was taken of ("" when unknown or gone: then files
// can be downloaded but not restored in place).
type SnapshotBrowse struct {
	Snapshot  string          `json:"snapshot"`
	Origin    string          `json:"origin"`
	Path      string          `json:"path"` // inside the snapshot, "" = its top
	Entries   []SnapshotEntry `json:"entries"`
	Truncated bool            `json:"truncated"` // more entries than are listed
}

// SnapshotRestoreRequest brings Path (inside Snapshot) back into the live
// subvolume. Mode "copy" restores beside the current one under a new name;
// "replace" puts it back at its own path, after a safety snapshot.
type SnapshotRestoreRequest struct {
	Snapshot string `json:"snapshot"`
	Path     string `json:"path"`
	Mode     string `json:"mode"`
}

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
