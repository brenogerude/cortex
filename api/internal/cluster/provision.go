// internal/cluster/provision.go - starting a simulated agent on this
// machine: a systemd transient unit "cortex-agent-<name>" (or a setsid child
// where systemd is absent). Other machines join by themselves (join.go).
package cluster

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// UnitPrefix names agent units.
const UnitPrefix = "cortex-agent-"

// RemoteDir is where a joined machine keeps its daemons.
const RemoteDir = "/srv/cortex-agent"

// Exec starts agents with this binary.
type Exec struct {
	Binary  string   // path of the cortex-networkd binary run for simulated agents
	Dir     string   // <storage>/agents: per-agent data and bundle, this machine
	Prefix  []string // sudo -n when not root
	Systemd bool
	Run     func(ctx context.Context, argv ...string) ([]byte, error) // nil: exec
}

func (e *Exec) run(ctx context.Context, argv ...string) ([]byte, error) {
	if e.Run != nil {
		return e.Run(ctx, argv...)
	}
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s: %v: %s", argv[0], err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// AgentArgs is the command line of a node program (cortex-core as a node,
// cortex-networkd, cortex-storaged, cortex-containersd: it serves its one capability) running as
// agent name with its files under root. baseline: it also manages the
// host's baseline. listen is the core's gRPC address for the master; ""
// for a module, which serves its core on its unix socket only
// (LocalSocket) and so takes no -listen.
func AgentArgs(binary, root, name, listen string, baseline bool) []string {
	args := []string{binary, "-env", "/dev/null", "-setup", filepath.Join(root, "setup.toml"), "-name=" + name}
	if listen != "" {
		args = append(args, "-listen="+listen)
	}
	return append(args, "-pki="+filepath.Join(root, "pki"), "-baseline="+strconv.FormatBool(baseline))
}

// SetupToml is the setup.toml of an agent whose files live under root.
func SetupToml(root string) string {
	return fmt.Sprintf("# Written by the Cortex master for this agent.\n"+
		"# A node serves its own web UI; the master runs the cluster.\n"+
		"[node]\nmaster = false\n\n"+
		"[storage]\ndir = %q\nretention = \"24h\"\n", filepath.Join(root, "data"))
}

func unitArgs(a Agent, logFile string) []string {
	argv := []string{"systemd-run", "--unit=" + UnitPrefix + a.Name, "--collect", "--quiet",
		"--description=Cortex agent " + a.Name, "--property=Restart=on-failure"}
	if logFile != "" {
		argv = append(argv, "--property=StandardOutput=append:"+logFile, "--property=StandardError=append:"+logFile)
	}
	if a.Simulated {
		argv = append(argv, "--setenv=SYSTEM_MOCK=1")
	}
	// Run as this master's user, not as root through sudo: its socket is
	// 0600, so only its owner can dial it.
	if uid := os.Geteuid(); uid != 0 {
		argv = append(argv, "--uid="+strconv.Itoa(uid), "--gid="+strconv.Itoa(os.Getegid()))
	}
	return append(argv, "--")
}

func (e *Exec) Start(ctx context.Context, a Agent, bundleDir string) error {
	if !a.Local() {
		return fmt.Errorf("%s is on another machine: it joins by itself", a.Name)
	}
	return e.startLocal(ctx, a, bundleDir)
}

func (e *Exec) Stop(ctx context.Context, a Agent) error {
	unit := UnitPrefix + a.Name
	if !a.Local() {
		return nil // a joined machine runs its own units
	}
	if e.Systemd {
		_, err := e.run(ctx, append(append([]string{}, e.Prefix...), "systemctl", "stop", unit)...)
		return err
	}
	b, err := os.ReadFile(filepath.Join(e.Dir, a.Name, "agent.pid"))
	if err != nil {
		return err
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	return nil
}

func (e *Exec) startLocal(ctx context.Context, a Agent, bundleDir string) error {
	root := filepath.Join(e.Dir, a.Name) // bundleDir is root/pki
	if err := os.WriteFile(filepath.Join(root, "setup.toml"), []byte(SetupToml(root)), 0o600); err != nil {
		return err
	}
	logFile := filepath.Join(root, "agent.log")
	// Simulated: it runs on a fake host, so it never owns this host's baseline,
	// and on this master's machine, so no web UI (this master holds its port).
	// It serves the master on its unix socket under root (Agent.Socket).
	args := append(AgentArgs(e.Binary, root, a.Name, "", false), "-http=")
	if e.Systemd {
		argv := append(append(append([]string{}, e.Prefix...), unitArgs(a, logFile)...), args...)
		_, err := e.run(ctx, argv...)
		return err
	}
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Env = os.Environ()
	if a.Simulated {
		cmd.Env = append(cmd.Env, "SYSTEM_MOCK=1")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return os.WriteFile(filepath.Join(root, "agent.pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
}
