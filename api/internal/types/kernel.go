package types

// KernelEvent is one storage-related kernel message (or a run of identical
// ones, collapsed: Count and LastAt) that Cortex picked out of the kernel log.
type KernelEvent struct {
	At       string `json:"at"`     // first occurrence, RFC3339
	LastAt   string `json:"lastAt"` // last occurrence of the same message
	Count    int    `json:"count"`
	Kind     string `json:"kind"`     // "disk-io" | "link" | "fs" | "crash"
	Severity string `json:"severity"` // "bad" | "warn"
	Device   string `json:"device"`   // kernel name at the time ("sda"), "" when not about one disk
	DiskID   string `json:"diskId"`   // the disk's ID at the time, "" when unknown
	Disk     string `json:"disk"`     // its alias at the time
	Message  string `json:"message"`  // the kernel's own words
	Boot     string `json:"boot"`     // "current" | "previous"
	// Expected says why Cortex caused this message itself (it re-attached
	// the disk, say); such events flag no disk. "" for anything else.
	Expected string `json:"expected"`
}

// LastBoot says how the boot before this one ended. Clean is false when
// it stopped without the normal shutdown (power loss, hang, panic, reset);
// Crash lists what the kernel left behind then (panic records, crash
// messages, the last storage errors).
type LastBoot struct {
	Checked bool          `json:"checked"`
	Clean   bool          `json:"clean"`
	EndedAt string        `json:"endedAt"` // last message of that boot, RFC3339
	Detail  string        `json:"detail"`
	Crash   []KernelEvent `json:"crash"`
}

// KernelLog is the Disks page's view of the kernel log: recent storage
// events (newest first) and how the last boot ended.
type KernelLog struct {
	Available bool `json:"available"` // false when the kernel log cannot be read (no journalctl)
	// SeenAt is when the user last marked the events as seen (RFC3339, ""
	// never): events that ended before it flag no disk.
	SeenAt   string        `json:"seenAt"`
	Events   []KernelEvent `json:"events"`
	LastBoot LastBoot      `json:"lastBoot"`
}
