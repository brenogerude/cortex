// internal/types/accounts.go - the Users and Groups page: the Linux accounts
// of one machine, what each may do (sudo, SSH, Cortex, Samba) and its groups.
package types

// SSHAccess is how an account may enter over SSH: not at all, with a key
// only, or with a password as well as a key.
type SSHAccess string

const (
	SSHOff      SSHAccess = "off"
	SSHKeyOnly  SSHAccess = "key"
	SSHPassword SSHAccess = "password"
)

// SSHKey is one public key in an account's authorized_keys. Restricted marks
// a line with options (a forced command, an address), which Cortex shows but
// never writes.
type SSHKey struct {
	Type        string `json:"type"`
	Bits        int    `json:"bits"`
	Comment     string `json:"comment"`
	Fingerprint string `json:"fingerprint"`
	Restricted  bool   `json:"restricted"`
}

// PasswordState is what /etc/shadow says of a password, never the hash:
// set, locked (kept but refused), none (nothing to type) or empty (anyone
// gets in without one).
type PasswordState string

const (
	PasswordSet    PasswordState = "set"
	PasswordLocked PasswordState = "locked"
	PasswordNone   PasswordState = "none"
	PasswordEmpty  PasswordState = "empty"
)

// AccountUser is one Linux account. Groups holds every group it is in, its
// primary one included. Admin means it can run anything as root. System marks
// a package's account, shown only. SambaStale means File Sharing may still take
// another password: this one was changed outside Cortex, or Samba's was set there. Protected, when set, says why it can be
// neither changed nor removed. KeysError says why its keys cannot be read.
type AccountUser struct {
	Name           string        `json:"name"`
	UID            int           `json:"uid"`
	FullName       string        `json:"fullName"`
	Home           string        `json:"home"`
	Shell          string        `json:"shell"`
	PrimaryGroup   string        `json:"primaryGroup"`
	Groups         []string      `json:"groups"`
	Password       PasswordState `json:"password"`
	Disabled       bool          `json:"disabled"`
	Admin          bool          `json:"admin"`
	SudoNoPassword bool          `json:"sudoNoPassword"`
	Cortex         bool          `json:"cortex"`
	SSH            SSHAccess     `json:"ssh"`
	Keys           []SSHKey      `json:"keys"`
	KeysError      string        `json:"keysError"`
	Samba          bool          `json:"samba"`
	SambaStale     bool          `json:"sambaStale"`
	System         bool          `json:"system"`
	Protected      string        `json:"protected"`
	Self           bool          `json:"self"`
}

// AccountGroup is one Linux group. Members are the accounts listed in it,
// Primary the ones it is the main group of. Note says what being in it
// grants, when that is not obvious. Protected, when set, says why it cannot
// be removed.
type AccountGroup struct {
	Name      string   `json:"name"`
	GID       int      `json:"gid"`
	Members   []string `json:"members"`
	Primary   []string `json:"primary"`
	System    bool     `json:"system"`
	Note      string   `json:"note"`
	Protected string   `json:"protected"`
}

// SSHState is the SSH server as the page sees it. Managed means Cortex's own
// list says who may enter; before that, every account with a login shell and
// a credential may. Foreign, when set, says why Cortex leaves the list alone.
type SSHState struct {
	Installed bool           `json:"installed"`
	Managed   bool           `json:"managed"`
	Foreign   string         `json:"foreign"`
	Pending   *PendingChange `json:"pending,omitempty"`
}

// AccountsData is the Users and Groups page.
type AccountsData struct {
	Users      []AccountUser  `json:"users"`
	Groups     []AccountGroup `json:"groups"`
	Shells     []string       `json:"shells"`
	AdminGroup string         `json:"adminGroup"`
	LoginGroup string         `json:"loginGroup"`
	SSH        SSHState       `json:"ssh"`
	Samba      bool           `json:"samba"`
}

// NewAccount is the body of POST /api/accounts/users. Password empty creates
// an account with none; Keys is the text of one or more public keys.
type NewAccount struct {
	Name     string    `json:"name"`
	FullName string    `json:"fullName"`
	Shell    string    `json:"shell"`
	Groups   []string  `json:"groups"`
	Password string    `json:"password"`
	SSH      SSHAccess `json:"ssh"`
	Keys     string    `json:"keys"`
}

// AccountChange is the body of PUT /api/accounts/users/:name: only the fields
// that are set change. Groups is the whole list, without the primary one.
type AccountChange struct {
	FullName       *string   `json:"fullName,omitempty"`
	Shell          *string   `json:"shell,omitempty"`
	Groups         *[]string `json:"groups,omitempty"`
	SudoNoPassword *bool     `json:"sudoNoPassword,omitempty"`
	Disabled       *bool     `json:"disabled,omitempty"`
}

// AccountPassword is the body of the password routes.
type AccountPassword struct {
	Password string `json:"password"`
}

// AccountSamba is the body of PUT /api/accounts/users/:name/samba: the
// account's own password, or, with New, the one it gets from now on.
type AccountSamba struct {
	Password string `json:"password"`
	New      bool   `json:"new"`
}

// AccountLock is the body of PUT /api/accounts/users/:name/lock.
type AccountLock struct {
	Locked bool `json:"locked"`
}

// AccountSSH is the body of PUT /api/accounts/users/:name/ssh.
type AccountSSH struct {
	Access SSHAccess `json:"access"`
}

// AccountKeys is the body of POST /api/accounts/users/:name/keys.
type AccountKeys struct {
	Keys string `json:"keys"`
}

// NewGroup is the body of POST /api/accounts/groups.
type NewGroup struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// GroupMembers is the body of PUT /api/accounts/groups/:name.
type GroupMembers struct {
	Members []string `json:"members"`
}
