// internal/types/sync.go
package types

// DatasetSync is one daemon dataset against the master's copy of it.
type DatasetSync struct {
	Module string `json:"module"`
	Name   string `json:"name"`
	// DaemonVersion is the daemon's version at the last check; CopyVersion
	// the master's copy (0: none yet).
	DaemonVersion int64  `json:"daemonVersion"`
	CopyVersion   int64  `json:"copyVersion"`
	CopyModified  string `json:"copyModified,omitempty"`
	SyncedAt      string `json:"syncedAt,omitempty"`
	// State: in-sync (the copy matches the daemon), behind (the daemon is
	// older than the copy: it lost or rolled back its state; Restore puts
	// the copy back), diverged (same version, different content: nothing is
	// overwritten).
	State string `json:"state"`
}

// NodeSync is one daemon's datasets.
type NodeSync struct {
	Node      string        `json:"node"`
	CheckedAt string        `json:"checkedAt,omitempty"`
	Error     string        `json:"error,omitempty"`
	Datasets  []DatasetSync `json:"datasets"`
}

// SyncStatus is GET /api/sync-status: reconciliation per daemon.
type SyncStatus struct {
	Nodes []NodeSync `json:"nodes"`
}
