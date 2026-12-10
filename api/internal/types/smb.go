// internal/types/smb.go - the live Samba service: daemon state from systemd
// and the [global] settings of smb.conf. Shares are not part of this: they
// belong to Shared Folders.
package types

// SmbUnit is one Samba daemon as systemd reports it.
type SmbUnit struct {
	Name     string `json:"name"`     // smbd | nmbd
	Load     string `json:"load"`     // loaded | not-found
	Active   string `json:"active"`   // active | inactive | failed | activating ...
	Sub      string `json:"sub"`      // running | dead ...
	UnitFile string `json:"unitFile"` // enabled | disabled | masked | ""
	Since    string `json:"since"`    // when it last became active, systemd's text
}

// SmbGlobal is the [global] settings the UI edits. An empty string means the
// line is absent and Samba's default applies.
type SmbGlobal struct {
	Workgroup    string `json:"workgroup"`
	NetbiosName  string `json:"netbiosName"`
	ServerString string `json:"serverString"`
	MinProtocol  string `json:"minProtocol"` // "" | SMB2 | SMB2_10 | SMB3 | SMB3_11
	Encryption   string `json:"encryption"`  // "" | off | if_required | desired | required
	GuestAccess  bool   `json:"guestAccess"` // map to guest = bad user
}

// SmbStatus is everything the SMB tab shows.
type SmbStatus struct {
	Installed  bool      `json:"installed"`
	Running    bool      `json:"running"` // smbd active
	Enabled    bool      `json:"enabled"` // smbd starts at boot
	Units      []SmbUnit `json:"units"`
	Global     SmbGlobal `json:"global"`
	Defaults   SmbGlobal `json:"defaults"` // what an empty field falls back to
	Shares     []string  `json:"shares"`   // section names, read-only here
	ConfigPath string    `json:"configPath"`
	Error      string    `json:"error"` // set when smb.conf could not be read
}

// SmbServiceRequest is POST /api/smb/service.
type SmbServiceRequest struct {
	Unit   string `json:"unit"`   // smbd | nmbd: each daemon is managed on its own
	Action string `json:"action"` // start | stop | restart | enable | disable
}

// ShareParam is one extra smb.conf line in a share that the form has no
// field for (create mask, vfs objects ...). Only allowlisted keys are accepted.
type ShareParam struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Share is one [share] section of smb.conf.
type Share struct {
	Name       string       `json:"name"`
	Path       string       `json:"path"`
	Comment    string       `json:"comment"`
	Enabled    bool         `json:"enabled"` // available = yes: served over SMB
	ReadOnly   bool         `json:"readOnly"`
	Browseable bool         `json:"browseable"`
	GuestOK    bool         `json:"guestOk"`
	ValidUsers []string     `json:"validUsers"` // empty: every authenticated user
	Custom     []ShareParam `json:"custom"`

	// Read-only facts about the path, filled when listing.
	PathOK      bool   `json:"pathOk"`
	PathProblem string `json:"pathProblem"` // why the path cannot be served
	Suggested   string `json:"suggested"`   // a folder of the same name on a mounted pool
	Subvolume   bool   `json:"subvolume"`   // the path is a btrfs subvolume, so it can be snapshotted
	// SnapshotPolicy names the snapshot policy on exactly this path, "" for none.
	SnapshotPolicy string `json:"snapshotPolicy"`

	// CreateSubvolume, on save only: when the path does not exist yet, make it
	// as a btrfs subvolume (its parent must exist) before the share is written.
	CreateSubvolume bool `json:"createSubvolume"`
}

// SharesData is the Shared Folders page.
type SharesData struct {
	Shares     []Share  `json:"shares"`
	Roots      []string `json:"roots"` // mounted pools and volumes a share can live on
	Users      []string `json:"users"` // Samba accounts (pdbedit -L)
	ConfigPath string   `json:"configPath"`
	Error      string   `json:"error"`
}
