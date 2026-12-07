// internal/joinnode/user.go - the account a joined node's daemons run as.
// Nothing of Cortex runs as root: every unit runs as ServiceUser, a system
// account with no password and passwordless sudo, and reaches root through
// `sudo -n` only for host commands and root-owned files (lib/privfs). Only the
// one-shot installer (`... | sudo sh`, then `cortex-core join`) runs as root,
// to create that account and write the units. The programs stay owned by
// root: a service able to rewrite its own binary is an escalation path.
package joinnode

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/cluster"
	"cortex/api/lib/privfs"
	"cortex/api/lib/sudo"
)

// ServiceUser is the user and group every joined daemon runs as.
const ServiceUser = "cortex"

// sudoersFile grants ServiceUser passwordless sudo when it has none yet.
const sudoersFile = "/etc/sudoers.d/cortex"

// isRoot is a var so tests can take either side of the escalation.
var isRoot = func() bool { return os.Geteuid() == 0 }

// asRoot is argv as root: as is when this process is root, through `sudo -n`
// otherwise.
func asRoot(argv ...string) []string {
	if isRoot() {
		return argv
	}
	return append([]string{"sudo", "-n"}, argv...)
}

// runCmd runs argv as root, with its output in the error.
func runCmd(ctx context.Context, argv ...string) error {
	argv = asRoot(argv...)
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", strings.Join(argv, " "), err, sudo.Clean(out))
	}
	return nil
}

// EnsureServiceUser makes ServiceUser exist with passwordless sudo. It runs
// as root (the installer, or a node still running as root moving to it).
// An account that already has passwordless sudo is left as it is.
func EnsureServiceUser(ctx context.Context, run func(ctx context.Context, argv ...string) error) error {
	if run(ctx, "id", "-u", ServiceUser) != nil {
		if err := run(ctx, "useradd", "--system", "--user-group", "--shell", "/usr/sbin/nologin", ServiceUser); err != nil {
			return fmt.Errorf("create user %s: %w", ServiceUser, err)
		}
	}
	if run(ctx, "runuser", "-u", ServiceUser, "--", "sudo", "-n", "true") == nil {
		return nil
	}
	if err := run(ctx, "usermod", "-aG", "sudo", ServiceUser); err != nil {
		return fmt.Errorf("add %s to group sudo: %w", ServiceUser, err)
	}
	tmp := sudoersFile + ".new"
	if err := os.WriteFile(tmp, []byte(ServiceUser+" ALL=(ALL:ALL) NOPASSWD: ALL\n"), 0o440); err != nil {
		return err
	}
	if err := run(ctx, "visudo", "-cf", tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("sudoers for %s: %w", ServiceUser, err)
	}
	return os.Rename(tmp, sudoersFile)
}

// mkdirOwned creates dir (0700) for ServiceUser. Root creates it and hands
// it over later (chownTree); ServiceUser itself goes through sudo when the
// parent (RemoteDir) is root's.
func mkdirOwned(dir string) error {
	err := os.MkdirAll(dir, 0o700)
	if !errors.Is(err, fs.ErrPermission) || isRoot() {
		return err
	}
	return runCmd(context.Background(), "install", "-d", "-m", "0700", "-o", ServiceUser, "-g", ServiceUser, dir)
}

// chownTree gives dir and everything under it to ServiceUser. Only root needs
// it: files ServiceUser writes are its own already.
func chownTree(dir string) error {
	if !isRoot() {
		return nil
	}
	u, err := user.Lookup(ServiceUser)
	if err != nil {
		return fmt.Errorf("user %s: %w", ServiceUser, err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

// removeTree deletes dir, through sudo when its parent is root's.
func removeTree(ctx context.Context, dir string) error {
	err := os.RemoveAll(dir)
	if !errors.Is(err, fs.ErrPermission) || isRoot() {
		return err
	}
	return runCmd(ctx, "rm", "-rf", "--", dir)
}

// withServiceUser returns a unit with User= and Group= set to ServiceUser in
// its [Service] section, and whether it changed.
func withServiceUser(unit string) (string, bool) {
	lines := strings.Split(unit, "\n")
	out := make([]string, 0, len(lines)+2)
	changed, inService, seen := false, false, map[string]bool{}
	flush := func() {
		for _, k := range []string{"User", "Group"} {
			if inService && !seen[k] {
				out = append(out, k+"="+ServiceUser)
				changed = true
			}
		}
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			flush()
			inService, seen = t == "[Service]", map[string]bool{}
		}
		if k, v, ok := strings.Cut(t, "="); ok && inService && (k == "User" || k == "Group") {
			seen[k] = true
			if v != ServiceUser {
				l, changed = k+"="+ServiceUser, true
			}
		}
		if inService && t == "" {
			flush()
			inService = false
		}
		out = append(out, l)
	}
	flush()
	return strings.Join(out, "\n"), changed
}

// DropRoot moves a joined node that still runs as root (installed before its
// units named a user) to ServiceUser: it makes the account, hands the node's
// daemon directories over, sets User= and Group= in its units and restarts
// them, this one last. A no-op unless this process is root and node has a
// unit in unitDir. Run once at start; a failure is logged and the node keeps
// running as it is.
func DropRoot(ctx context.Context, node, dir, unitDir string) {
	if !isRoot() {
		return
	}
	own := cluster.UnitPrefix + node
	if _, err := os.Stat(filepath.Join(unitDir, own+".service")); err != nil {
		return
	}
	if err := dropRoot(ctx, node, dir, unitDir, runCmd); err != nil {
		log.Printf("cortex: still running as root: %v", err)
	}
}

func dropRoot(ctx context.Context, node, dir, unitDir string, run func(ctx context.Context, argv ...string) error) error {
	if err := EnsureServiceUser(ctx, run); err != nil {
		return err
	}
	own := cluster.UnitPrefix + node
	paths, err := filepath.Glob(filepath.Join(unitDir, own+"*.service"))
	if err != nil {
		return err
	}
	var units []string
	for _, p := range paths {
		unit := strings.TrimSuffix(filepath.Base(p), ".service")
		if unit != own && !(strings.HasPrefix(unit, own+"-") && unitRe.MatchString(unit)) {
			continue
		}
		if err := chownTree(filepath.Join(dir, strings.TrimPrefix(unit, cluster.UnitPrefix))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if next, changed := withServiceUser(string(b)); changed {
			if err := privfs.WriteFileAtomic(p, []byte(next), 0o644); err != nil {
				return err
			}
			units = append(units, unit)
		}
	}
	if len(units) == 0 {
		return nil
	}
	if err := run(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	units = cluster.RestartOrder(node, units)
	log.Printf("cortex: moving %s to user %s", strings.Join(units, ", "), ServiceUser)
	go func() {
		time.Sleep(time.Second)
		if err := run(context.Background(), append([]string{"systemctl", "restart", "--no-block"}, units...)...); err != nil {
			log.Printf("cortex: restart as %s: %v", ServiceUser, err)
		}
	}()
	return nil
}
