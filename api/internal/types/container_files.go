// internal/types/container_files.go
package types

// ContainerPlace is a folder or file of the server a container was given,
// where the file editor starts. Path is its name in the container, Host on
// the server. Why says why it is not edited here.
type ContainerPlace struct {
	Path     string `json:"path"`
	Host     string `json:"host"`
	Kind     string `json:"kind"` // dir, file, or "" when Why is set
	ReadOnly bool   `json:"readOnly"`
	Why      string `json:"why,omitempty"`
}

// ContainerPlaces is every one of a container.
type ContainerPlaces struct {
	Places []ContainerPlace `json:"places"`
}

// ContainerFile is one thing in a folder. Link: a symlink to it.
type ContainerFile struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"` // dir, file, other
	Link     bool   `json:"link,omitempty"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// ContainerFolder is one folder of a container, as it is on the server. More:
// it holds more than is listed.
type ContainerFolder struct {
	Path    string          `json:"path"`
	Host    string          `json:"host"`
	Entries []ContainerFile `json:"entries"`
	More    bool            `json:"more,omitempty"`
}

// ContainerText is one text file. Hash names this content: a change says
// which one it was made from.
type ContainerText struct {
	Path     string `json:"path"`
	Host     string `json:"host"`
	Text     string `json:"text"`
	Hash     string `json:"hash"`
	Modified string `json:"modified"`
}

// ContainerTextEdit is a new text for a file. Base is the Hash it was made
// from; "" writes over whatever is there. Confirm is the container's name,
// for a protected one that is restarted.
type ContainerTextEdit struct {
	Path    string `json:"path"`
	Text    string `json:"text"`
	Base    string `json:"base,omitempty"`
	Confirm string `json:"confirm,omitempty"`
}

// ContainerFileChange makes Path (Folder: a folder), renames it to To, or
// removes it.
type ContainerFileChange struct {
	Path   string `json:"path"`
	To     string `json:"to,omitempty"`
	Folder bool   `json:"folder,omitempty"`
}

// FileState is what came of applying a file.
type FileState string

const (
	// FileSaved: written, nothing was restarted.
	FileSaved FileState = "saved"
	// FileApplied: the container runs with it.
	FileApplied FileState = "applied"
	// FileRefused: the program does not accept it; the old text is back and
	// nothing was restarted.
	FileRefused FileState = "refused"
	// FileUndone: the container ended with it, so the old text is back and
	// it runs with that.
	FileUndone FileState = "undone"
	// FileDown: the container does not stay up, with the new text (Back is
	// false) or the old one.
	FileDown FileState = "down"
)

// ContainerFileOutcome is what came of saving or applying a file. Said is
// what the program printed about it; Hash is the file's now.
type ContainerFileOutcome struct {
	State FileState `json:"state"`
	Said  string    `json:"said,omitempty"`
	Back  bool      `json:"back,omitempty"`
	Hash  string    `json:"hash"`
}

// ContainerFileVersion is one earlier text of a file, kept when it was
// changed here.
type ContainerFileVersion struct {
	ID   string `json:"id"`
	At   string `json:"at"`
	Size int64  `json:"size"`
}

// ContainerFileVersions are those of one file, newest first.
type ContainerFileVersions struct {
	Versions []ContainerFileVersion `json:"versions"`
}
