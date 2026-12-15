// internal/joinnode - the node side of joining a master (the master side is
// internal/cluster/join.go). The install script the join command pipes into
// sh downloads cortex-core into RemoteDir, then runs `cortex-core join`: it
// detects the modules this machine can run (DetectModules), downloads their
// programs from the master, makes one key per part (the node's core and
// each module daemon), sends their certificate requests with the token, and
// installs what comes back as systemd units cortex-agent-<name>, enabled and
// started, running as ServiceUser (user.go), never as root. Keys stay on this machine. Every program is checked against the
// sha256 the master announces (/sums), the CA the claim brings back against
// the fingerprint the script carries (-ca-sha256), and an https master with
// a self-made certificate is trusted by its public key only (-pin).
package joinnode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"cortex/api/internal/cluster"
	"cortex/api/internal/types"
	"cortex/api/lib/privfs"
	"cortex/api/pkg/shared/pki"
)

// Options is one join.
type Options struct {
	Master       string // http://host:port
	Token        string
	Dir          string   // where the programs are; each part lives in Dir/<name>
	Capabilities []string // the modules to install; empty or "auto": detect them
	UnitDir      string   // /etc/systemd/system
	Arch         string   // GOARCH of the module programs to fetch (default this program's)
	// Pin is the base64 sha256 of the master's public key (https with a
	// self-made certificate); "" checks the certificate normally.
	Pin string
	// CASHA256 is the hex sha256 of the CA certificate (DER) the claim
	// must bring back.
	CASHA256 string
	HTTP     *http.Client
	Run      func(ctx context.Context, argv ...string) error
	Log      func(format string, a ...any)
	// Detect lists the modules this machine can run (default DetectModules
	// on the live /sys).
	Detect func() []string
}

// Main runs `<daemon> join ...` and returns the exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	o := Options{UnitDir: "/etc/systemd/system"}
	var caps string
	fs.StringVar(&o.Master, "master", "", "the master's URL, http://host:port")
	fs.StringVar(&o.Token, "token", "", "the one-time join token")
	fs.StringVar(&o.Dir, "dir", cluster.RemoteDir, "where the daemon programs are")
	fs.StringVar(&caps, "capabilities", "auto", "comma-separated modules to install (network, storage); auto: detect them")
	fs.StringVar(&o.Pin, "pin", "", "base64 sha256 of the master's public key (https with a self-made certificate)")
	fs.StringVar(&o.CASHA256, "ca-sha256", "", "hex sha256 of the cluster CA certificate the master must send")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if caps != "" && caps != "auto" {
		o.Capabilities = strings.Split(caps, ",")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := Install(ctx, o); err != nil {
		fmt.Fprintf(os.Stderr, "cortex: join failed: %v\n", err)
		return 1
	}
	return 0
}

// Install claims the join and installs every daemon it returns.
func Install(ctx context.Context, o Options) error {
	if o.Master == "" || o.Token == "" {
		return errors.New("-master and -token are required")
	}
	if !sha256Re.MatchString(o.CASHA256) {
		return errors.New("-ca-sha256 is required: the cluster CA's fingerprint, from the join script")
	}
	if o.HTTP == nil {
		c, err := joinClient(o.Master, o.Pin, 30*time.Second)
		if err != nil {
			return err
		}
		o.HTTP = c
	}
	if o.Run == nil {
		o.Run = runCmd
	}
	if o.Log == nil {
		o.Log = func(f string, a ...any) { fmt.Printf("cortex: "+f+"\n", a...) }
	}
	if o.Detect == nil {
		o.Detect = func() []string {
			_, err := exec.LookPath("docker")
			return DetectModules("/sys", err == nil)
		}
	}
	if o.Arch == "" {
		o.Arch = runtime.GOARCH
	}
	mods := o.Capabilities
	if len(mods) == 0 {
		mods = o.Detect()
		if len(mods) == 0 {
			o.Log("no module detected: this node exports Cortex's core only")
		} else {
			o.Log("detected modules: %s", strings.Join(mods, ", "))
		}
	}
	parts := []string{cluster.CoreModule}
	for _, m := range mods {
		m = strings.ToLower(strings.TrimSpace(m))
		if m == "" || m == cluster.CoreModule {
			continue
		}
		if cluster.UnitOf(m) == "" {
			return fmt.Errorf("unknown module %q (known: network, storage)", m)
		}
		parts = append(parts, m)
	}
	// The module programs come from the master while the token is live,
	// each checked against the sha256 it announces.
	var sums map[string]string
	if len(parts) > 1 {
		var err error
		if sums, err = fetchSums(ctx, o); err != nil {
			return err
		}
	}
	for _, m := range parts[1:] {
		unit := cluster.UnitOf(m)
		if err := fetchProgram(ctx, o, unit, sums[unit+"/"+o.Arch]); err != nil {
			return err
		}
	}

	keys := map[string][]byte{}
	claim := types.JoinClaim{CSRs: map[string]string{}}
	for _, c := range parts {
		csr, key, err := pki.NewCSR(c)
		if err != nil {
			return err
		}
		keys[c], claim.CSRs[c] = key, string(csr)
	}
	o.Log("asking %s to sign this machine's keys", o.Master)
	bundle, err := claimJoin(ctx, o, claim)
	if err != nil {
		return err
	}
	if got, err := caFingerprint(bundle.CA); err != nil || got != o.CASHA256 {
		return fmt.Errorf("the master sent a CA certificate whose sha256 is not %s: refusing it (%v)", o.CASHA256, err)
	}

	if err := EnsureServiceUser(ctx, o.Run); err != nil {
		return err
	}
	var units []string
	for _, d := range bundle.Daemons {
		key, ok := keys[d.Capability]
		if !ok {
			return fmt.Errorf("the master sent an unexpected daemon %s", d.Name)
		}
		if err := installDaemon(o, bundle.CA, d, key); err != nil {
			return fmt.Errorf("install %s: %w", d.Name, err)
		}
		units = append(units, cluster.UnitPrefix+d.Name)
	}
	if err := o.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := o.Run(ctx, append([]string{"systemctl", "enable", "--now"}, units...)...); err != nil {
		return err
	}
	for _, d := range bundle.Daemons {
		o.Log("%s runs as %s.service, port %d", d.Name, cluster.UnitPrefix+d.Name, d.Port)
	}
	o.Log("joined as node %s. The master's Nodes page shows it within a few seconds.", bundle.Node)
	return nil
}

// joinClient is the client of a join: pinned to the master's public key
// when pin is set (a self-made certificate no system store trusts), else
// with the system's certificate checks.
func joinClient(master, pin string, timeout time.Duration) (*http.Client, error) {
	c := &http.Client{Timeout: timeout}
	if pin == "" {
		return c, nil
	}
	if !strings.HasPrefix(master, "https://") {
		return nil, errors.New("-pin needs an https master")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{
		// The chain is not checked against a store: VerifyConnection below
		// accepts only the pinned key, on every connection.
		InsecureSkipVerify: true, //nolint:gosec // replaced by the pin check
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the master sent no certificate")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if got := base64.StdEncoding.EncodeToString(sum[:]); got != pin {
				return fmt.Errorf("the master's public key is %s, the join command pinned %s", got, pin)
			}
			return nil
		},
	}
	c.Transport = tr
	return c, nil
}

// caFingerprint is the hex sha256 of a PEM certificate's DER.
func caFingerprint(certPEM string) (string, error) {
	b, _ := pem.Decode([]byte(certPEM))
	if b == nil {
		return "", errors.New("the CA certificate is not PEM")
	}
	sum := sha256.Sum256(b.Bytes)
	return hex.EncodeToString(sum[:]), nil
}

// fetchSums is the sha256 the master announces for each program it holds,
// by "<unit>/<arch>".
func fetchSums(ctx context.Context, o Options) (map[string]string, error) {
	url := strings.TrimRight(o.Master, "/") + "/api/join/" + o.Token + "/sums"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := o.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("program checksums: %w", err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, fmt.Errorf("program checksums: the master answered %s", res.Status)
	}
	var out map[string]string
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("program checksums: %w", err)
	}
	return out, nil
}

// fetchProgram downloads unit's program for this machine into o.Dir. sum is
// the sha256 (hex) the download must have; a mismatch leaves the installed
// program as it was.
func fetchProgram(ctx context.Context, o Options, unit, sum string) error {
	if !sha256Re.MatchString(sum) {
		return fmt.Errorf("program %s: the master announced no checksum for %s", unit, o.Arch)
	}
	url := strings.TrimRight(o.Master, "/") + "/api/join/" + o.Token + "/bin/" + unit + "/" + o.Arch
	o.Log("downloading %s for %s", unit, o.Arch)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := o.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", unit, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: the master answered %s", unit, res.Status)
	}
	// In memory, then installed whole: o.Dir is root's, so a node running
	// as ServiceUser installs the program through sudo, owned by root.
	h := sha256.New()
	body, err := io.ReadAll(io.TeeReader(io.LimitReader(res.Body, maxProgram), h))
	if err != nil {
		return fmt.Errorf("download %s: %w", unit, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("program %s: checksum mismatch: sha256 %s, the master announced %s", unit, got, sum)
	}
	return privfs.WriteFileAtomic(filepath.Join(o.Dir, unit), body, 0o755)
}

// maxProgram bounds one downloaded program.
const maxProgram = 512 << 20

// DetectModules lists the modules this machine can run, read from sysfs
// under sys (/sys): containers when Docker is installed, network when it has two or more physical Ethernet ports
// (one WAN, one LAN: it can route), storage when it has a disk beside the
// one it boots from (two or more real block disks).
func DetectModules(sys string, docker bool) []string {
	var out []string
	if docker {
		out = append(out, "containers")
	}
	if ethernetPorts(sys) >= 2 {
		out = append(out, "network")
	}
	if dataDisks(sys) >= 2 {
		out = append(out, "storage")
	}
	sort.Strings(out)
	return out
}

// ethernetPorts counts the physical Ethernet interfaces: backed by a device,
// ARP type 1, not wireless.
func ethernetPorts(sys string) int {
	es, _ := os.ReadDir(filepath.Join(sys, "class", "net"))
	n := 0
	for _, e := range es {
		dir := filepath.Join(sys, "class", "net", e.Name())
		if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "phy80211")); err == nil {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "type")); err != nil || strings.TrimSpace(string(b)) != "1" {
			continue
		}
		n++
	}
	return n
}

// virtualDisk names block devices that are not disks of their own.
var virtualDisk = []string{"loop", "ram", "zram", "sr", "md", "dm-", "nbd", "fd"}

// dataDisks counts the block disks with a size: no virtual devices and no
// eMMC boot partitions.
func dataDisks(sys string) int {
	es, _ := os.ReadDir(filepath.Join(sys, "block"))
	n := 0
	for _, e := range es {
		name := e.Name()
		skip := strings.Contains(name, "boot") || strings.HasSuffix(name, "rpmb")
		for _, p := range virtualDisk {
			skip = skip || strings.HasPrefix(name, p)
		}
		if skip {
			continue
		}
		b, err := os.ReadFile(filepath.Join(sys, "block", name, "size"))
		if size, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err != nil || size == 0 {
			continue
		}
		n++
	}
	return n
}

func claimJoin(ctx context.Context, o Options, claim types.JoinClaim) (types.JoinBundle, error) {
	body, _ := json.Marshal(claim)
	url := strings.TrimRight(o.Master, "/") + "/api/join/" + o.Token + "/claim"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return types.JoinBundle{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := o.HTTP.Do(req)
	if err != nil {
		return types.JoinBundle{}, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return types.JoinBundle{}, errors.New(e.Error)
		}
		return types.JoinBundle{}, fmt.Errorf("the master answered %s", res.Status)
	}
	var out types.JoinBundle
	if err := json.Unmarshal(b, &out); err != nil {
		return types.JoinBundle{}, fmt.Errorf("the master's answer: %w", err)
	}
	if len(out.Daemons) == 0 {
		return types.JoinBundle{}, errors.New("the master sent no daemons")
	}
	return out, nil
}

// installDaemon writes a part's certificates, its setup.toml ([node] master
// = false) and its unit, and hands the part's directory to ServiceUser, the
// account the unit runs as.
func installDaemon(o Options, ca string, d types.JoinDaemon, key []byte) error {
	root := filepath.Join(o.Dir, d.Name)
	pkiDir := filepath.Join(root, "pki")
	if err := mkdirOwned(root); err != nil {
		return err
	}
	if err := os.MkdirAll(pkiDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o700); err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{filepath.Join(pkiDir, pki.CACert), []byte(ca), 0o644},
		{filepath.Join(pkiDir, pki.NodeCert), []byte(d.Cert), 0o644},
		{filepath.Join(pkiDir, pki.NodeKey), key, 0o600},
		{filepath.Join(root, "setup.toml"), []byte(cluster.SetupToml(root)), 0o600},
	}
	for _, f := range files {
		if err := os.WriteFile(f.path, f.data, f.mode); err != nil {
			return err
		}
	}
	if err := chownTree(root); err != nil {
		return err
	}
	return privfs.WriteFileAtomic(filepath.Join(o.UnitDir, cluster.UnitPrefix+d.Name+".service"), []byte(Unit(o.Dir, d)), 0o644)
}

// Unit is the systemd unit of a joined daemon.
func Unit(dir string, d types.JoinDaemon) string {
	root := filepath.Join(dir, d.Name)
	// The core takes the master's calls on its port; a module only its
	// core's, relayed on the module's unix socket (rpc.Relay), so no -listen.
	listen := ""
	if d.Capability == cluster.CoreModule {
		listen = "0.0.0.0:" + strconv.Itoa(d.Port)
	}
	args := cluster.AgentArgs(filepath.Join(dir, d.Unit), root, d.Name, listen, d.Baseline)
	desc := "Cortex " + d.Capability + " daemon " + d.Name + " (joined node)"
	if d.Capability == cluster.CoreModule {
		desc = "Cortex core " + d.Name + " (joined node)"
	}
	return "[Unit]\n" +
		"Description=" + desc + "\n" +
		"After=network-online.target\n" +
		"Wants=network-online.target\n\n" +
		"[Service]\n" +
		"ExecStart=" + strings.Join(args, " ") + "\n" +
		"Restart=on-failure\n" +
		"RestartSec=5\n" +
		"User=" + ServiceUser + "\n" +
		"Group=" + ServiceUser + "\n\n" +
		"[Install]\n" +
		"WantedBy=multi-user.target\n"
}
