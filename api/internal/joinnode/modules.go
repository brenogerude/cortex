// internal/joinnode/modules.go - a joined node's core adding or removing one
// module daemon of its instance when the master asks (over its mutual-TLS
// channel): the key of a new daemon is made here and never leaves the
// machine; the master signs its certificate request.
package joinnode

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/pki"
)

// keyTTL is how long a key made for a certificate request waits for its
// certificate.
const keyTTL = 10 * time.Minute

// Modules adds and removes the module daemons of one joined node.
type Modules struct {
	Node    string // this node's name: its daemons are <node>-<module>
	Dir     string // where the programs and per-daemon dirs are
	UnitDir string // /etc/systemd/system
	Run     func(ctx context.Context, argv ...string) error
	Log     func(format string, a ...any)
	Now     func() time.Time

	mu   sync.Mutex
	keys map[string]pendingKey // daemon -> key waiting for its certificate
}

type pendingKey struct {
	key     []byte
	expires time.Time
}

func (m *Modules) defaults() {
	if m.Run == nil {
		m.Run = runCmd
	}
	if m.Log == nil {
		m.Log = func(string, ...any) {}
	}
	if m.Now == nil {
		m.Now = time.Now
	}
	if m.UnitDir == "" {
		m.UnitDir = "/etc/systemd/system"
	}
}

// moduleOf is the module of daemon name of this node ("" when name is not one).
func (m *Modules) moduleOf(name string) string {
	mod, ok := strings.CutPrefix(name, m.Node+"-")
	if !ok || m.Node == "" {
		return ""
	}
	for _, x := range cluster.Modules {
		if x == mod {
			return mod
		}
	}
	return ""
}

// CSR makes the key of daemon name and returns its certificate request.
func (m *Modules) CSR(name string) (string, error) {
	m.defaults()
	if m.moduleOf(name) == "" {
		return "", fmt.Errorf("%q is not a module daemon of node %s", name, m.Node)
	}
	csr, key, err := pki.NewCSR(name)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keys == nil {
		m.keys = map[string]pendingKey{}
	}
	now := m.Now()
	for k, p := range m.keys {
		if now.After(p.expires) {
			delete(m.keys, k)
		}
	}
	m.keys[name] = pendingKey{key: key, expires: now.Add(keyTTL)}
	return string(csr), nil
}

// Install downloads the daemon's program, writes its certificates, setup and
// unit, and starts it. It needs the key CSR made for it.
func (m *Modules) Install(ctx context.Context, req types.NodeModuleRequest) error {
	m.defaults()
	d := req.Daemon
	mod := m.moduleOf(d.Name)
	switch {
	case mod == "":
		return fmt.Errorf("%q is not a module daemon of node %s", d.Name, m.Node)
	case d.Capability != mod || d.Unit != cluster.UnitOf(mod) || d.Baseline:
		return fmt.Errorf("%s: module %q, program %q do not match", d.Name, d.Capability, d.Unit)
	case req.Arch != runtime.GOARCH:
		return fmt.Errorf("programs for %s, this machine runs %s", req.Arch, runtime.GOARCH)
	case !sha256Re.MatchString(req.SHA256):
		return fmt.Errorf("bad sha256 %q", req.SHA256)
	case d.Port <= 0 || d.Port > 65535:
		return fmt.Errorf("bad port %d", d.Port)
	case req.Master == "" || req.Token == "" || req.CA == "" || d.Cert == "":
		return fmt.Errorf("master, token, CA and certificate are required")
	}
	m.mu.Lock()
	p, ok := m.keys[d.Name]
	delete(m.keys, d.Name)
	m.mu.Unlock()
	if !ok || m.Now().After(p.expires) {
		return fmt.Errorf("no key waits for %s: ask for its certificate request first", d.Name)
	}
	o := Options{Master: req.Master, Token: req.Token, Dir: m.Dir, UnitDir: m.UnitDir, Arch: req.Arch, HTTP: defaultHTTP(), Log: m.Log}
	if err := fetchProgram(ctx, o, d.Unit, req.SHA256); err != nil {
		return err
	}
	if err := installDaemon(o, req.CA, d, p.key); err != nil {
		return fmt.Errorf("install %s: %w", d.Name, err)
	}
	unit := cluster.UnitPrefix + d.Name
	if err := m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := m.Run(ctx, "systemctl", "enable", "--now", unit); err != nil {
		return err
	}
	m.Log("added %s: %s runs as %s.service, port %d", mod, d.Name, unit, d.Port)
	return nil
}

// Remove stops daemon name and deletes its unit, certificates and data. The
// program stays (another daemon or a later add may use it).
func (m *Modules) Remove(ctx context.Context, name string) error {
	m.defaults()
	if m.moduleOf(name) == "" {
		return fmt.Errorf("%q is not a module daemon of node %s", name, m.Node)
	}
	unit := cluster.UnitPrefix + name
	if err := m.Run(ctx, "systemctl", "disable", "--now", unit); err != nil {
		m.Log("remove %s: %v (removing its files anyway)", name, err)
	}
	if err := os.Remove(filepath.Join(m.UnitDir, unit+".service")); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := m.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(m.Dir, name)); err != nil {
		return err
	}
	m.Log("removed %s", name)
	return nil
}

// runCmd runs argv, with its output in the error.
func runCmd(ctx context.Context, argv ...string) error {
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// defaultHTTP downloads a program from the master.
func defaultHTTP() *http.Client { return &http.Client{Timeout: 3 * time.Minute} }
