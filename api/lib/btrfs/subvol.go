// api/lib/btrfs/subvol.go - subvolume and snapshot commands, and the check
// that tells a subvolume from a plain folder.
package btrfs

import (
	"os"
	"strings"
	"syscall"
)

// subvolumeIno is the inode number btrfs gives the root folder of every
// subvolume (BTRFS_FIRST_FREE_OBJECTID); plain files and folders start above it.
const subvolumeIno = 256

// IsSubvolume reports whether path is the root of a btrfs subvolume. It is
// only meaningful for a path on a btrfs filesystem.
func IsSubvolume(path string) (bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && fi.IsDir() && uint64(st.Ino) == subvolumeIno, nil
}

// SnapshotArgv takes a read-only snapshot of the subvolume src at dst.
func SnapshotArgv(src, dst string) []string {
	return []string{"btrfs", "subvolume", "snapshot", "-r", src, dst}
}

// SubvolumeCreateArgv creates an empty subvolume at path.
func SubvolumeCreateArgv(path string) []string {
	return []string{"btrfs", "subvolume", "create", path}
}

// SubvolumeDeleteArgv deletes the subvolume (or snapshot) at path.
func SubvolumeDeleteArgv(path string) []string {
	return []string{"btrfs", "subvolume", "delete", path}
}

// SubvolumeEntry is one line of `btrfs subvolume list -p -q -u`.
type SubvolumeEntry struct {
	ID, Gen, Parent  int
	UUID, ParentUUID string // ParentUUID "" when not a snapshot
	Rel              string
}

// SubvolumeListArgv lists every subvolume with parent, uuid and parent uuid;
// with readOnly only the read-only ones.
func SubvolumeListArgv(mount string, readOnly bool) []string {
	if readOnly {
		return []string{"btrfs", "subvolume", "list", "-r", mount}
	}
	return []string{"btrfs", "subvolume", "list", "-p", "-q", "-u", mount}
}

// GetDefaultArgv prints the subvolume a plain mount of the pool opens.
func GetDefaultArgv(mount string) []string {
	return []string{"btrfs", "subvolume", "get-default", mount}
}

// SetReadOnlyArgv sets or clears a subvolume's read-only flag.
func SetReadOnlyArgv(path string, ro bool) []string {
	v := "false"
	if ro {
		v = "true"
	}
	return []string{"btrfs", "property", "set", "-ts", path, "ro", v}
}

// SnapshotRWArgv takes a writable snapshot of src at dst.
func SnapshotRWArgv(src, dst string) []string {
	return []string{"btrfs", "subvolume", "snapshot", src, dst}
}

// ParseSubvolumeList reads `btrfs subvolume list` output. Lines look like
// "ID 257 gen 12 parent 5 top level 5 parent_uuid - uuid 6f.. path media".
func ParseSubvolumeList(text string) []SubvolumeEntry {
	var out []SubvolumeEntry
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "ID" {
			continue
		}
		_, rel, ok := strings.Cut(line, " path ")
		if !ok {
			continue
		}
		e := SubvolumeEntry{
			ID: atoi(valueAfter(f, "ID")), Gen: atoi(valueAfter(f, "gen")), Parent: atoi(valueAfter(f, "parent")),
			UUID: valueAfter(f, "uuid"), ParentUUID: valueAfter(f, "parent_uuid"), Rel: strings.TrimPrefix(strings.TrimSpace(rel), "<FS_TREE>/"),
		}
		if e.ParentUUID == "-" {
			e.ParentUUID = ""
		}
		if e.UUID == "-" {
			e.UUID = ""
		}
		out = append(out, e)
	}
	return out
}

// ParseDefaultID reads `btrfs subvolume get-default`: "ID 5 (FS_TREE)" or
// "ID 258 gen 3 top level 5 path x".
func ParseDefaultID(text string) int {
	return atoi(valueAfter(strings.Fields(text), "ID"))
}
