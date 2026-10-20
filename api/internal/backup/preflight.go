// internal/backup/preflight.go - before a copy starts, the disk it writes to
// must be mounted read-write and must finish a small flushed write. A disk
// whose link corrupts writes (or that btrfs switched to read-only after
// errors) fails here in seconds with a plain message, instead of minutes into
// the copy with rsync's "Broken pipe" and signal codes.
package backup

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	mountsFile   = "/proc/self/mounts"
	probeSize    = 1 << 20
	probeTimeout = 60 * time.Second
)

// mountOptions returns the mount point and options of the filesystem that
// holds dir (the longest mount point that contains it).
func mountOptions(dir string) (string, string) {
	b, err := os.ReadFile(mountsFile)
	if err != nil {
		return "", ""
	}
	best, opts := "", ""
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		mp := strings.ReplaceAll(f[1], `\040`, " ")
		if within(dir, mp) || mp == "/" {
			if len(mp) > len(best) {
				best, opts = mp, f[3]
			}
		}
	}
	return best, opts
}

// Probe checks that dir accepts writes: the filesystem is not read-only, and
// a 1 MiB file is written, flushed to the disk and removed within
// probeTimeout. dir is created when missing.
func Probe(dir string) error {
	if mp, opts := mountOptions(dir); mp != "" {
		for _, o := range strings.Split(opts, ",") {
			if o == "ro" {
				return fmt.Errorf("%s is mounted read-only. btrfs does this after write errors: check the disk's link errors on the Disks page, then remount it", mp)
			}
		}
	}
	done := make(chan error, 1)
	go func() {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			done <- fmt.Errorf("cannot create %s: %v", dir, err)
			return
		}
		p := filepath.Join(dir, ".cortex-write-check")
		f, err := os.Create(p)
		if err != nil {
			done <- fmt.Errorf("cannot write in %s: %v", dir, err)
			return
		}
		buf := make([]byte, probeSize)
		_, _ = rand.Read(buf)
		_, err = f.Write(buf)
		if err == nil {
			err = f.Sync()
		}
		_ = f.Close()
		_ = os.Remove(p)
		if err != nil {
			done <- fmt.Errorf("the disk rejected a 1 MiB test write in %s (%v): check the disk's link errors on the Disks page", dir, err)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(probeTimeout):
		return fmt.Errorf("a 1 MiB test write in %s did not finish in %s: the disk is hung or dropping off the bus", dir, probeTimeout)
	}
}

// explainFailure turns rsync's view of a dead receiver into what happened.
// probeErr is a fresh Probe of the destination after the failure.
func explainFailure(rsyncErr string, probeErr error) string {
	if probeErr != nil {
		return "The destination disk stopped accepting writes during the copy: " + probeErr.Error() + ". (rsync: " + rsyncErr + ")"
	}
	l := strings.ToLower(rsyncErr)
	if strings.Contains(l, "sigusr1") || strings.Contains(l, "broken pipe") || strings.Contains(l, "exit 10") || strings.Contains(l, "exit 12") {
		return "rsync's writing side stopped unexpectedly (the destination disk failed or briefly disconnected, then recovered). (rsync: " + rsyncErr + ")"
	}
	return rsyncErr
}
