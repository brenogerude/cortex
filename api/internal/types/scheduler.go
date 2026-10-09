// internal/types/scheduler.go
package types

// CronJob is one scheduled job. ID is "<user>:<line>" for a user crontab job
// (the only kind the page edits) and "<file>:<line>" for a system one.
// Describe is the schedule in words when it has a common shape; NextRun is
// RFC3339, empty for @reboot or a disabled job.
type CronJob struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	User     string `json:"user"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Enabled  bool   `json:"enabled"`
	Editable bool   `json:"editable"`
	Describe string `json:"describe"`
	NextRun  string `json:"nextRun"`
}

// CronSource is one crontab the page read. Rev is a hash of its text, sent
// back with every edit so a crontab changed meanwhile is never overwritten.
type CronSource struct {
	Name     string `json:"name"`
	User     string `json:"user"`
	Editable bool   `json:"editable"`
	Rev      string `json:"rev"`
	Error    string `json:"error"`
}

// SystemTimer is one systemd timer (read-only). Next and Last are RFC3339,
// empty when never.
type SystemTimer struct {
	Unit      string `json:"unit"`
	Activates string `json:"activates"`
	Next      string `json:"next"`
	Last      string `json:"last"`
}

// SchedulerData is the Scheduler page. Users are the accounts a new job may
// run as.
type SchedulerData struct {
	Jobs     []CronJob     `json:"jobs"`
	Sources  []CronSource  `json:"sources"`
	Timers   []SystemTimer `json:"timers"`
	Users    []string      `json:"users"`
	TimeZone string        `json:"timeZone"`
}

// CronJobRequest creates (ID empty) or replaces (ID set) one user crontab
// job. Rev must match the crontab's current Rev for a replace.
type CronJobRequest struct {
	ID       string `json:"id"`
	Rev      string `json:"rev"`
	User     string `json:"user"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	Enabled  bool   `json:"enabled"`
}
