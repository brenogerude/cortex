// internal/backup/browse.go - folder listings for the source picker and the
// restore explorer. Only paths on a mounted pool are listed; symlinks are
// shown but never followed.
package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/types"
)

// Browse lists one folder.
func (s *Service) Browse(ctx context.Context, path string) (types.BrowseData, error) {
	roots := s.roots(ctx)
	p, err := cleanPath(path, "the folder", roots)
	if err != nil {
		return types.BrowseData{}, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return types.BrowseData{}, fmt.Errorf("%w: %s does not exist", ErrNotFound, p)
	}
	if !fi.IsDir() {
		return types.BrowseData{}, invalid("%s is not a folder", p)
	}
	des, err := os.ReadDir(p)
	if err != nil {
		return types.BrowseData{}, fmt.Errorf("read %s: %w", p, err)
	}
	root := rootOf(p, roots)
	out := types.BrowseData{Path: p, Root: root, Entries: []types.BrowseEntry{}}
	if p != root {
		out.Parent = filepath.Dir(p)
	}
	for _, de := range des {
		e := types.BrowseEntry{Name: de.Name(), IsDir: de.IsDir(), Symlink: de.Type()&os.ModeSymlink != 0}
		if info, err := de.Info(); err == nil {
			if !e.IsDir {
				e.Size = info.Size()
			}
			e.Modified = info.ModTime().UTC().Format(time.RFC3339)
		}
		out.Entries = append(out.Entries, e)
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	if len(out.Entries) > maxEntries {
		out.Entries, out.Truncated = out.Entries[:maxEntries], true
	}
	return out, nil
}
