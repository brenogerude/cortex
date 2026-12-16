// internal/containers/folders.go - looking at folders of this machine as
// root: what a path holds, how large it is, and the folders in it to pick
// from. Nothing here changes a file.
package containers

import (
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
)

// sizeTimeout bounds measuring one folder; a larger one has no size.
const sizeTimeout = 100 * time.Second

// lookScript says of each path, a line each: none, dir or file; how many
// things are in it (up to 1000); the KiB free there and on which mount; and
// where it really is. Its own words are the only thing with a tab in it.
const lookScript = `for p; do
  k=none n=0
  if [ -d "$p" ]; then k=dir; n=$(find "$p" -mindepth 1 -maxdepth 1 ! -name lost+found ! -name .snapshots 2>/dev/null | head -n 1000 | wc -l)
  elif [ -e "$p" ]; then k=file n=1; fi
  q=$p; rest=
  while [ ! -d "$q" ]; do rest=/$(basename "$q")$rest; q=$(dirname "$q"); done
  set -- $(df -Pk "$q" | tail -n 1) ; free=$4; shift 5; on=$*
  printf '%s\t%d\t%s\t%s\t%s\n' "$k" "$n" "$free" "$on" "$(cd "$q" && pwd -P)$rest"
done`

// looked is one path as lookScript sees it.
type looked struct {
	kind    string
	entries int
	free    int64
	mount   string
	real    string
}

// root runs argv as root.
func (s *Service) root(ctx context.Context, argv ...string) (string, error) {
	out, said, err := s.d.Exec(ctx, append(slices.Clone(s.d.Root), argv...))
	if err != nil {
		if said = strings.TrimSpace(said); said != "" {
			return out, errors.New(said)
		}
	}
	return out, err
}

func (s *Service) look(ctx context.Context, paths []string) (map[string]looked, error) {
	out := map[string]looked{}
	for _, p := range paths { // one call each: "set --" in the script spends them
		if _, ok := out[p]; ok {
			continue
		}
		text, err := s.root(ctx, "sh", "-c", lookScript, "sh", p)
		if err != nil {
			return out, err
		}
		f := strings.Split(strings.TrimSuffix(text, "\n"), "\t")
		if len(f) != 5 {
			return out, errors.New("could not look at " + p)
		}
		v := looked{kind: f[0], mount: f[3], real: path.Clean(f[4])}
		v.entries, _ = strconv.Atoi(f[1])
		v.free, _ = strconv.ParseInt(f[2], 10, 64)
		v.free <<= 10
		out[p] = v
	}
	return out, nil
}

// Sizes measures folders, as many as it can in the time one call has.
func (s *Service) Sizes(ctx context.Context, paths []string) (types.MoveSizes, error) {
	out := types.MoveSizes{Sizes: map[string]int64{}}
	ctx, cancel := context.WithTimeout(ctx, sizeTimeout)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	gate := make(chan struct{}, 2) // disks seek: more at once is slower
	for _, p := range paths {
		if !path.IsAbs(p) {
			return out, errors.New(p + " is not a full path")
		}
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			text, _ := s.root(ctx, "du", "-sk", "--", path.Clean(p))
			if f := strings.Fields(text); len(f) > 0 && ctx.Err() == nil {
				if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					mu.Lock()
					out.Sizes[p] = n << 10
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	return out, nil
}

// Folders lists the folders in p, for a picker; "" starts at the first pool.
func (s *Service) Folders(ctx context.Context, p string) (types.ContainerFolders, error) {
	out := types.ContainerFolders{Folders: []string{}, Starts: []string{}}
	if s.d.Host.Mounts != nil {
		mounted, _ := s.d.Host.Mounts()
		for _, m := range mounted {
			if strings.HasPrefix(m, "/mnt/") || strings.HasPrefix(m, "/media/") || strings.HasPrefix(m, "/srv/") {
				out.Starts = append(out.Starts, m)
			}
		}
	}
	slices.Sort(out.Starts)
	out.Starts = append(slices.Compact(out.Starts), "/")
	if p == "" {
		p = out.Starts[0]
	}
	if !path.IsAbs(p) {
		return out, errors.New("not a full path")
	}
	out.Path = path.Clean(p)
	if out.Path != "/" {
		out.Parent = path.Dir(out.Path)
	}
	text, err := s.root(ctx, "find", "-H", out.Path, "-mindepth", "1", "-maxdepth", "1", "-type", "d")
	if err != nil {
		return out, err
	}
	for _, l := range strings.Split(text, "\n") {
		if n := path.Base(l); l != "" && n != "lost+found" && n != ".snapshots" {
			out.Folders = append(out.Folders, n)
		}
	}
	slices.SortFunc(out.Folders, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out, nil
}
