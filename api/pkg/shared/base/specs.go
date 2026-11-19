package base

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cortex/api/internal/types"
	"cortex/api/lib/host"
)

// specsFile keeps what this machine is (OS, kernel, CPU, RAM, board,
// accelerators) in <storage>/specs.json: probed once, on the first start,
// then read from the file. None of it changes on its own; the kernel is the
// one fact an upgrade moves, so a kernel other than the running one probes
// again. Nodes > Refresh specs probes on demand (Refresh).
type specsFile struct {
	Path    string                                             // "": probe every time, keep nothing
	Probe   func(ctx context.Context) (types.HostSpecs, error) // host.Specs
	Running func() string                                      // the running kernel release
	mu      sync.Mutex
}

// machineSpecs is this process's specs file; Path is set at startup.
var machineSpecs = &specsFile{}

// hostSpecs is what this machine is, as every node sends it in Hello.
func hostSpecs() types.HostSpecs { return machineSpecs.Get() }

func (f *specsFile) defaults() {
	if f.Probe == nil {
		f.Probe = host.Specs
	}
	if f.Running == nil {
		f.Running = func() string {
			b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
			return strings.TrimSpace(string(b))
		}
	}
}

// Get reads the file, probing (and saving) only when it is missing,
// unreadable or names another kernel than the running one.
func (f *specsFile) Get() types.HostSpecs {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defaults()
	if f.Path != "" {
		if b, err := os.ReadFile(f.Path); err == nil {
			var sp types.HostSpecs
			if json.Unmarshal(b, &sp) == nil && sp.Kernel != "" {
				if run := f.Running(); run == "" || run == sp.Kernel {
					return sp
				}
				log.Printf("host specs: kernel %s, saved %s: probing again", f.Running(), sp.Kernel)
			}
		}
	}
	sp, err := f.probeLocked(context.Background())
	if err != nil {
		log.Printf("host specs: %v", err)
	}
	return sp
}

// Refresh probes the machine again and saves what it found.
func (f *specsFile) Refresh(ctx context.Context) (types.HostSpecs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.defaults()
	return f.probeLocked(ctx)
}

func (f *specsFile) probeLocked(ctx context.Context) (types.HostSpecs, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sp, err := f.Probe(ctx)
	if err != nil || f.Path == "" || sp.Kernel == "" {
		return sp, err
	}
	b, _ := json.MarshalIndent(sp, "", "  ")
	tmp := f.Path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err == nil {
		if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err == nil {
			if err := os.Rename(tmp, f.Path); err != nil {
				log.Printf("host specs: save %s: %v", f.Path, err)
			}
		} else {
			log.Printf("host specs: save %s: %v", f.Path, err)
		}
	}
	return sp, nil
}
