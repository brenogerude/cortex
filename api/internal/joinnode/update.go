// internal/joinnode/update.go - a joined node updating itself in place: the
// master sends the programs to install (with their sha256) and the units to
// restart over the mutual-TLS channel it already has; the node downloads
// each program with the one-time token, checks it, installs it, and restarts
// its units. Certificates, setup and data stay as they are.
package joinnode

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
)

// sha256Re is a hex sha256.
var sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// UpdateOptions is where one node's programs live and how it restarts them.
type UpdateOptions struct {
	Node string // this node's name: only its own units restart
	Dir  string // where the programs are (the directory of this program)
	HTTP *http.Client
	// Restart restarts units without waiting (default systemctl restart
	// --no-block); it runs after the reply, so it may stop this process.
	Restart func(units []string) error
	Log     func(format string, a ...any)
}

// SelfUpdate checks req, then downloads and installs every program in it.
// It returns the restart of req.Units, for the caller to run once it has
// answered the master. Nothing is restarted when a download fails; programs
// already installed by then take effect at the next restart. With req.Pin
// the downloads trust only the master's pinned public key (its certificate
// is self-made), whatever o.HTTP holds.
func SelfUpdate(ctx context.Context, o UpdateOptions, req types.NodeUpdateRequest) (func(), error) {
	if req.Pin != "" {
		c, err := joinClient(req.Master, req.Pin, 3*time.Minute)
		if err != nil {
			return nil, fmt.Errorf("update: %w", err)
		}
		o.HTTP = c
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 3 * time.Minute}
	}
	if o.Log == nil {
		o.Log = log.Printf
	}
	if o.Restart == nil {
		o.Restart = func(units []string) error {
			argv := append([]string{"restart", "--no-block"}, units...)
			if out, err := exec.Command("systemctl", argv...).CombinedOutput(); err != nil {
				return fmt.Errorf("systemctl %s: %v: %s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	if err := checkUpdate(o.Node, req); err != nil {
		return nil, err
	}
	fo := Options{Master: req.Master, Token: req.Token, Dir: o.Dir, Arch: req.Arch, HTTP: o.HTTP, Log: o.Log}
	for _, p := range req.Programs {
		if err := fetchProgram(ctx, fo, p.Unit, p.SHA256); err != nil {
			return nil, err
		}
	}
	// The core's own unit last, whatever order the master sent.
	units := cluster.RestartOrder(o.Node, req.Units)
	return func() {
		// Give the reply time to leave before this process may be stopped.
		time.Sleep(500 * time.Millisecond)
		o.Log("update: restarting %s", strings.Join(units, ", "))
		if err := o.Restart(units); err != nil {
			o.Log("update: %v", err)
		}
	}, nil
}

// checkUpdate refuses a request this node must not act on: a CPU other than
// its own, a program Cortex does not ship, a bad sha256, or a unit that is
// not one of this node's.
func checkUpdate(node string, req types.NodeUpdateRequest) error {
	if node == "" {
		return fmt.Errorf("this instance does not know its node name")
	}
	if req.Master == "" || req.Token == "" {
		return fmt.Errorf("master and token are required")
	}
	if req.Arch != runtime.GOARCH {
		return fmt.Errorf("programs for %s, this machine runs %s", req.Arch, runtime.GOARCH)
	}
	if len(req.Programs) == 0 || len(req.Units) == 0 {
		return fmt.Errorf("nothing to update")
	}
	for _, p := range req.Programs {
		if !shipped(p.Unit) {
			return fmt.Errorf("%q is not a Cortex program", p.Unit)
		}
		if !sha256Re.MatchString(p.SHA256) {
			return fmt.Errorf("%s: bad sha256 %q", p.Unit, p.SHA256)
		}
	}
	own := cluster.UnitPrefix + node
	for _, u := range req.Units {
		if u != own && !(strings.HasPrefix(u, own+"-") && unitRe.MatchString(u)) {
			return fmt.Errorf("%q is not a unit of node %s", u, node)
		}
	}
	return nil
}

// unitRe is a unit name a node's daemon can have.
var unitRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// shipped reports whether unit is a program a node can run.
func shipped(unit string) bool {
	for _, part := range []string{cluster.CoreModule, "network", "storage"} {
		if cluster.UnitOf(part) == unit {
			return true
		}
	}
	return false
}

// SelfDir is the directory of this program: where a joined node keeps
// every program (cluster.RemoteDir).
func SelfDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(exe), nil
}
