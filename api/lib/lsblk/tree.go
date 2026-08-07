// api/lib/lsblk/tree.go - what is already written on a disk: its partitions and
// the filesystem signatures lsblk sees on the disk and on each partition. Read
// by the pool guard so a disk that still holds data is never formatted silently.
package lsblk

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
)

// Node is one disk or partition and the signature on it, if any.
type Node struct {
	Name     string // "sdb", "sdb1"
	Path     string // "/dev/sdb1"
	Type     string // "disk", "part"
	FSType   string // "btrfs", "ext4", "" when blank
	Label    string
	UUID     string
	Mounts   []string // non-empty mountpoints
	Children []Node
}

// Tree reads the disks named (kernel names) with their partitions.
func Tree(ctx context.Context, names ...string) ([]Node, error) {
	args := []string{"-J", "-b", "-o", "NAME,PATH,TYPE,FSTYPE,LABEL,UUID,MOUNTPOINTS"}
	for _, n := range names {
		args = append(args, "/dev/"+n)
	}
	out, err := exec.CommandContext(ctx, "lsblk", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk tree: %w", err)
	}
	return ParseTree(out)
}

type rawNode struct {
	Name        string    `json:"name"`
	Path        *string   `json:"path"`
	Type        *string   `json:"type"`
	FSType      *string   `json:"fstype"`
	Label       *string   `json:"label"`
	UUID        *string   `json:"uuid"`
	Mountpoints []*string `json:"mountpoints"`
	Children    []rawNode `json:"children"`
}

// ParseTree decodes `lsblk -J -o NAME,PATH,TYPE,FSTYPE,LABEL,UUID,MOUNTPOINTS`.
// lsblk reports an unmounted node as mountpoints [null]; nulls are dropped.
func ParseTree(b []byte) ([]Node, error) {
	var raw struct {
		Blockdevices []rawNode `json:"blockdevices"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("lsblk tree: %w", err)
	}
	return convert(raw.Blockdevices), nil
}

func convert(in []rawNode) []Node {
	out := make([]Node, 0, len(in))
	for _, r := range in {
		n := Node{Name: r.Name, Path: str(r.Path), Type: str(r.Type), FSType: str(r.FSType), Label: str(r.Label), UUID: str(r.UUID)}
		for _, m := range r.Mountpoints {
			if m != nil && *m != "" {
				n.Mounts = append(n.Mounts, *m)
			}
		}
		n.Children = convert(r.Children)
		out = append(out, n)
	}
	return out
}

// Flatten returns the node and every descendant, parent first.
func (n Node) Flatten() []Node {
	out := []Node{n}
	for _, c := range n.Children {
		out = append(out, c.Flatten()...)
	}
	return out
}
