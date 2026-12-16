// internal/containers/snapshots.go - a snapshot of the folders a stack
// writes to, right before it changes. btrfs snapshots whole subvolumes, so
// each folder stands for the subvolume it is in. They are read-only, under
// <pool>/.snapshots/before-deploy/<stack>, where the Storage module lists
// them and restores from them.
package containers

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cortex/api/internal/types"
)

const (
	beforeDeploy = ".snapshots/before-deploy"
	// snapshotStamp is how every snapshot of Cortex is named.
	snapshotStamp = "2006-01-02_15-04-05"
)

// Subvolume is a btrfs subvolume and the mount point of its pool.
type Subvolume struct{ Path, Mount string }

// subvolumes lists, once each, what the folders a stack writes to are in.
func (s *Service) subvolumes(m model) []types.StackSubvolume {
	out := []types.StackSubvolume{}
	if s.d.Host.Subvolume == nil {
		return out
	}
	for _, n := range slices.Sorted(maps.Keys(m.Services)) {
		for _, v := range m.Services[n].Volumes {
			if v.Type != "bind" || v.ReadOnly {
				continue
			}
			sv, ok := s.d.Host.Subvolume(filepath.Clean(v.Source))
			if !ok {
				continue
			}
			i := slices.IndexFunc(out, func(o types.StackSubvolume) bool { return o.Path == sv.Path })
			if i < 0 {
				out = append(out, types.StackSubvolume{Path: sv.Path, Pool: sv.Mount})
				i = len(out) - 1
			}
			if !slices.Contains(out[i].Folders, v.Source) {
				out[i].Folders = append(out[i].Folders, v.Source)
			}
		}
	}
	return out
}

// snapshotScript takes a read-only snapshot of each subvolume and then runs
// the rest. Of each, the newest 5 are kept. Nothing runs when one fails.
// Arguments: how many, then source, folder and name of each, then the rest.
const snapshotScript = `thin() {
  for d in "$1/$2"-[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]_[0-9][0-9]-[0-9][0-9]-[0-9][0-9]; do [ -d "$d" ] && set -- "$@" "$d"; done
  shift 2
  while [ $# -gt 5 ]; do btrfs subvolume delete "$1" >/dev/null || return 0; shift; done
}
n=$1; stamp=$2; shift 2
while [ "$n" -gt 0 ]; do
  echo "Snapshot of $1"
  mkdir -p "$2" && btrfs subvolume snapshot -r "$1" "$2/$3-$stamp" >/dev/null || exit 1
  thin "$2" "$3"
  shift 3; n=$((n-1))
done
exec "$@"`

// snapshotArgs is what goes before a job's command line to snapshot want
// first, nil for none. Only what the stack writes to may be asked for.
func (s *Service) snapshotArgs(stack string, m model, want []string) ([]string, error) {
	if len(want) == 0 {
		return nil, nil
	}
	can := s.subvolumes(m)
	out := []string{"sh", "-c", snapshotScript, "sh", fmt.Sprint(len(want)), time.Now().Format(snapshotStamp)}
	for _, p := range want {
		i := slices.IndexFunc(can, func(v types.StackSubvolume) bool { return v.Path == p })
		if i < 0 {
			return nil, fmt.Errorf("%s is not a btrfs subvolume this stack writes to", p)
		}
		rel, _ := filepath.Rel(can[i].Pool, p)
		if rel == "." {
			rel = "pool"
		}
		out = append(out, p, filepath.Join(can[i].Pool, beforeDeploy, stack), strings.ReplaceAll(rel, "/", "_"))
	}
	return out, nil
}
