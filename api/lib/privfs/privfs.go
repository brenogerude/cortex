// lib/privfs - file writes into paths the service user may not own.
//
// Cortex manages the host: unit files, /etc/systemd/network, smb.conf, fstab,
// /etc/cron.d, sysfs and procfs knobs. It can run as root or as a non-root
// user with passwordless sudo (the deploy's SYSTEMD_USER). Every helper here
// tries the plain write first; only when that fails with a permission error
// and the process is not root does it repeat the operation through `sudo -n`,
// the same escalation the command adapters already use. A path the user can
// write (the storage dir) never touches sudo.
package privfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cortex/api/lib/sudo"
)

// sudoTimeout bounds one escalated file operation.
const sudoTimeout = 30 * time.Second

// runSudo runs `sudo -n argv...` with stdin. A var so tests can record calls.
var runSudo = func(stdin []byte, argv ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), sudoTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, argv...)...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sudo %s: %v: %s", strings.Join(argv, " "), err, sudo.Clean(out))
	}
	return nil
}

// isRoot is a var so tests can run the escalation path as any user.
var isRoot = func() bool { return os.Geteuid() == 0 }

// escalate reports whether err is a permission error sudo can get past.
func escalate(err error) bool { return errors.Is(err, fs.ErrPermission) && !isRoot() }

func mode(perm fs.FileMode) string { return strconv.FormatUint(uint64(perm.Perm()), 8) }

// WriteFile writes data to path in place, like os.WriteFile. For files that
// cannot be replaced by a rename: sysfs and procfs knobs. Escalated through
// `sudo tee`; a file that did not exist yet then gets perm.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	err := os.WriteFile(path, data, perm)
	if !escalate(err) {
		return err
	}
	_, statErr := os.Stat(path)
	if err := runSudo(data, "tee", path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		return runSudo(nil, "chmod", mode(perm), path)
	}
	return nil
}

// WriteFileAtomic replaces path with data so no reader ever sees half a file:
// a synced temp file beside path, renamed over it. Escalated, the data is
// staged in a private temp file, then root installs it beside path (owned by
// root, mode perm) and renames it over path.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	err := writeAtomic(path, data, perm)
	if !escalate(err) {
		return err
	}
	stage, err := os.CreateTemp("", "cortex-privfs-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	if _, err := stage.Write(data); err != nil {
		stage.Close()
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".cortex-tmp")
	if err := runSudo(nil, "install", "-m", mode(perm), "-o", "root", "-g", "root", stage.Name(), tmp); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	_ = runSudo(nil, "sync", tmp)
	if err := runSudo(nil, "mv", "-f", tmp, path); err != nil {
		_ = runSudo(nil, "rm", "-f", tmp)
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func writeAtomic(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Remove is os.Remove, escalated through `sudo rm -f`. A missing file still
// returns the not-exist error: removing it needs no privilege to find out.
func Remove(path string) error {
	err := os.Remove(path)
	if !escalate(err) {
		return err
	}
	return runSudo(nil, "rm", "-f", "--", path)
}

// Chown is os.Chown, escalated through `sudo chown`.
func Chown(path string, uid, gid int) error {
	err := os.Chown(path, uid, gid)
	if !escalate(err) {
		return err
	}
	return runSudo(nil, "chown", strconv.Itoa(uid)+":"+strconv.Itoa(gid), path)
}
