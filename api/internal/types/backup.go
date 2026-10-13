// internal/types/backup.go
package types

// BackupSchedule is when a job runs on its own. Frequency is manual, weekly,
// biweekly or monthly. Weekday (0 Sunday - 6 Saturday) applies to weekly and
// biweekly, Day (1-28) to monthly; Hour and Minute are the server's clock.
type BackupSchedule struct {
	Frequency string `json:"frequency"`
	Weekday   int    `json:"weekday"`
	Day       int    `json:"day"`
	Hour      int    `json:"hour"`
	Minute    int    `json:"minute"`
}

// BackupPacing protects the disks and the USB bus they share. The backup
// disk is SMR: it absorbs writes in a small fast cache zone and rewrites
// whole shingled bands from it, so a long continuous write fills the cache
// and stalls the drive, and heavy USB traffic has knocked adapters off the
// Orange Pi's bus. BwLimitKBps caps rsync's rate (0 is no cap); IdleIO runs
// it in the idle I/O class; RunMinutes/RestMinutes pause the copy (SIGSTOP)
// for RestMinutes after every RunMinutes of copying, so the drive can drain
// its cache (0 in either turns rests off); Fsync flushes each file to disk
// as it lands instead of in large bursts.
type BackupPacing struct {
	BwLimitKBps int  `json:"bwLimitKBps"`
	IdleIO      bool `json:"idleIO"`
	RunMinutes  int  `json:"runMinutes"`
	RestMinutes int  `json:"restMinutes"`
	Fsync       bool `json:"fsync"`
}

// BackupJob copies Sources (absolute folders or files on a pool) into
// Target. Each source lands in Target/<its name>, so a restore knows where
// every file came from. Mode is incremental (new and changed files are
// copied, nothing is deleted) or mirror (files gone from the source are
// deleted from its copy too). Pacing applies to its backups and restores.
// NextRun is RFC3339, empty when manual or disabled.
type BackupJob struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Sources  []string       `json:"sources"`
	Target   string         `json:"target"`
	Mode     string         `json:"mode"`
	Pacing   BackupPacing   `json:"pacing"`
	Schedule BackupSchedule `json:"schedule"`
	Enabled  bool           `json:"enabled"`
	NextRun  string         `json:"nextRun"`
	LastRun  *BackupRun     `json:"lastRun"`
}

// BackupJobRequest adds a job (ID empty) or replaces one.
type BackupJobRequest struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Sources  []string       `json:"sources"`
	Target   string         `json:"target"`
	Mode     string         `json:"mode"`
	Pacing   BackupPacing   `json:"pacing"`
	Schedule BackupSchedule `json:"schedule"`
	Enabled  bool           `json:"enabled"`
}

// BackupRun is one backup or restore. Kind is backup or restore; Trigger is
// manual or schedule; State is running, ok, failed or cancelled. Percent,
// Rate and Done come from rsync's progress while it runs (Percent is -1
// until rsync has counted the files). Resting is set while a rest period
// has the copy paused, until RestUntil (RFC3339); Paused while the user
// paused it (it stays paused until resumed, rest or not). Log is the tail of rsync's own
// messages and its closing summary. Command is the exact command line run.
type BackupRun struct {
	ID        string   `json:"id"`
	JobID     string   `json:"jobId"`
	JobName   string   `json:"jobName"`
	Kind      string   `json:"kind"`
	Trigger   string   `json:"trigger"`
	State     string   `json:"state"`
	Started   string   `json:"started"`
	Finished  string   `json:"finished"`
	Percent   int      `json:"percent"`
	Rate      string   `json:"rate"`
	Done      string   `json:"done"`
	Resting   bool     `json:"resting"`
	RestUntil string   `json:"restUntil"`
	Paused    bool     `json:"paused"`
	Command   string   `json:"command"`
	Error     string   `json:"error"`
	Log       []string `json:"log"`
}

// BackupRoot is a mounted pool or volume a source or target can live on.
type BackupRoot struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// BackupData is the whole Backup page. Running is the run in progress, if
// any (only one runs at a time); Status sums it up: idle, running, resting
// or paused. External lists rsync copies touching the pools that Cortex did
// not start (run by hand or by another tool). Runs is the history, newest
// first. IdleIO
// reports whether ionice exists on the server. Defaults is the protective
// pacing a new job starts with.
type BackupData struct {
	Jobs     []BackupJob    `json:"jobs"`
	Runs     []BackupRun    `json:"runs"`
	Running  *BackupRun     `json:"running"`
	Status   string         `json:"status"`
	External []ExternalCopy `json:"external"`
	Roots    []BackupRoot   `json:"roots"`
	TimeZone string         `json:"timeZone"`
	IdleIO   bool           `json:"idleIO"`
	Defaults BackupPacing   `json:"defaults"`
}

// ExternalCopy is an rsync running outside Cortex whose arguments name a
// path on a pool. PID is its process group; Since is RFC3339.
type ExternalCopy struct {
	PID     int    `json:"pid"`
	Command string `json:"command"`
	Since   string `json:"since"`
}

// BackupLogLine is one line of the live log stream. Seq increases through a
// run, so a client that reconnects drops the lines it already has.
type BackupLogLine struct {
	Seq  int64  `json:"seq"`
	Text string `json:"text"`
}

// BrowseEntry is one item of a folder listing. Size is bytes (files only);
// Modified is RFC3339. Symlinks are listed but never followed.
type BrowseEntry struct {
	Name     string `json:"name"`
	IsDir    bool   `json:"isDir"`
	Symlink  bool   `json:"symlink"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// BrowseData lists one folder. Parent is empty at a root. Truncated is set
// when the folder holds more entries than the page lists.
type BrowseData struct {
	Path      string        `json:"path"`
	Root      string        `json:"root"`
	Parent    string        `json:"parent"`
	Entries   []BrowseEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
}

// RestoreRequest copies Paths (absolute, inside the job's target) back.
// With Destination empty each item returns to where the job copied it from;
// otherwise all of them go into Destination. KeepExisting skips files that
// already exist at the destination instead of overwriting them.
type RestoreRequest struct {
	JobID        string   `json:"jobId"`
	Paths        []string `json:"paths"`
	Destination  string   `json:"destination"`
	KeepExisting bool     `json:"keepExisting"`
}
