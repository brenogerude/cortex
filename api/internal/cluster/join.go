// internal/cluster/join.go - adding a machine by having it join: the master
// never logs in to it. The page asks for a one-time join command (a node
// name, nothing else); run as root on the machine (only the installer: the
// daemons it sets up run as the cortex user), it downloads cortex-core
// built for that machine's CPU, which detects the modules the machine can
// run (network: two or more Ethernet ports; storage: a data disk beside the
// system disk; containers: Docker is installed), fetches their programs, makes a key per process and sends
// the certificate requests back with the token. The master signs them,
// records the node's core ([node] master = false: its own web UI, owning
// the host baseline) and one daemon per detected module at the address the request
// came from. The master dials the node's core only: a module's calls go to
// the core, which relays them to the module over its unix socket (relayVia,
// rpc.Relay). Private keys never leave the node; the token works once and
// expires.
//
// The node side is internal/joinnode.
package cluster

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// ErrJoinGone: the token was never issued, was used, or expired.
var ErrJoinGone = errors.New("this join command was used or has expired; create a new one on the Nodes page")

// JoinTTL is how long a join command works.
const JoinTTL = 30 * time.Minute

// Archs are the CPU types a node can be (GOARCH names).
var Archs = []string{"amd64", "arm64"}

// CoreModule names a joined node's own cortex-core in a claim.
const CoreModule = "core"

// unitOf is the program of each part a node can claim.
var unitOf = map[string]string{CoreModule: "cortex-core", string(node.Containers): "cortex-containersd", string(node.Network): "cortex-networkd", string(node.Storage): "cortex-storaged"}

// UnitOf is the program of a node part ("core" or a module); "" for an
// unknown one.
func UnitOf(part string) string { return unitOf[part] }

// portOffset places each part's gRPC port after the node's base port, so a
// node's ports do not depend on which modules it has. A joined node's ports
// are recorded with these, so one never changes.
var portOffset = map[string]int{CoreModule: 0, string(node.Network): 1, string(node.Storage): 2, string(node.Containers): 3}

// relayVia is where the master reaches a joined node's module: its node's
// core (address and certificate name), which relays the calls over the module unix sockets.
// ok is false for any other agent, dialed directly.
func relayVia(a Agent) (addr, core string, ok bool) {
	if !a.Joined || a.Node == "" || a.Name == a.Node || a.Local() || a.Simulated {
		return "", "", false
	}
	mod := strings.TrimPrefix(a.Name, a.Node+"-")
	off, known := portOffset[mod]
	if !known || mod == CoreModule || a.Port-off < 1 {
		return "", "", false
	}
	c := a
	c.Port = a.Port - off
	return c.Address(), a.Node, true
}

type joinTicket struct {
	node    string
	port    int
	expires time.Time
	// update: the ticket only downloads programs (an update of a node
	// already joined); it can never be claimed for certificates.
	update bool
	// pin is the base64 sha256 of the master's served public key (curl
	// --pinnedpubkey); "" when the node checks the certificate normally.
	pin string
}

// daemonName is the agent name of one part of a joined node: its core is
// the node name itself, a module daemon <node>-<module>.
func daemonName(nodeName, part string) string {
	if part == CoreModule {
		return nodeName
	}
	return nodeName + "-" + part
}

// sharedPartName reports a daemon name two different nodes would both hold
// (one's module daemon equal to the other's core or module daemon).
func sharedPartName(a, b string) (string, bool) {
	if a == b {
		return "", false
	}
	for _, pa := range sortedParts(unitOf) {
		for _, pb := range sortedParts(unitOf) {
			if n := daemonName(a, pa); n == daemonName(b, pb) {
				return n, true
			}
		}
	}
	return "", false
}

// Uninstall is the command that removes a joined daemon from its machine.
func Uninstall(name string) string {
	unit := UnitPrefix + name
	return fmt.Sprintf("sudo systemctl disable --now %s && sudo rm -rf /etc/systemd/system/%s.service %s/%s && sudo systemctl daemon-reload",
		unit, unit, RemoteDir, name)
}

// baseRe is what a master URL taken from the browser's Host may look like;
// it is written into a shell script.
var baseRe = regexp.MustCompile(`^https?://[A-Za-z0-9.\-\[\]:]+$`)

// pinRe is a base64 sha256 (webserver CertPin); it is written into a shell
// script.
var pinRe = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=$`)

// CreateJoin validates req and returns the command that joins a machine.
// base is this master's URL as the browser reached it (http://host:port).
// pin is the base64 sha256 of the public key this master serves over https
// (a self-made certificate a new node cannot verify otherwise); "" when the
// certificate is publicly trusted (a reverse proxy) or base is http.
func (s *Service) CreateJoin(req types.JoinRequest, base, pin string) (types.JoinTicket, error) {
	bad := func(f string, args ...any) (types.JoinTicket, error) {
		return types.JoinTicket{}, fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(f, args...))
	}
	if !baseRe.MatchString(base) {
		return bad("cannot tell this master's address from %q", base)
	}
	secure := strings.HasPrefix(base, "https://")
	if !secure {
		pin = ""
	}
	if pin != "" && !pinRe.MatchString(pin) {
		return bad("bad certificate pin %q", pin)
	}
	// The node's modules are not asked for: the node detects them and
	// claims one certificate per part (ClaimJoin).
	t := joinTicket{node: strings.TrimSpace(req.Name), port: req.Port, pin: pin}
	if t.port == 0 {
		t.port = rpc.DefaultPort
	}
	if t.port < 1024 || t.port+len(portOffset)-1 > 65535 {
		return bad("port must be between 1024 and %d", 65535-len(portOffset)+1)
	}
	if !nameRe.MatchString(t.node) {
		return bad("name must be lowercase letters, digits or dashes")
	}
	if t.node == rpc.MasterName || t.node == rpc.LocalNode {
		return bad("name must be 1-32 lowercase letters, digits or dashes")
	}
	var names []string
	for _, c := range sortedParts(unitOf) {
		n := daemonName(t.node, c)
		if !nameRe.MatchString(n) {
			return bad("name too long: %s must fit in 32 characters", n)
		}
		names = append(names, n)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return types.JoinTicket{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	t.expires = s.d.Now().Add(JoinTTL)

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.st.Agents {
		for _, n := range names {
			if o.Name == n {
				return bad("an agent named %s is already linked", n)
			}
		}
		// A joined node may claim a module later: "a" owning "a-network"
		// whether or not it has one yet, and "a-network" joining would take
		// node "a"'s module name (and the reverse).
		if o.Node != "" {
			if n, ok := sharedPartName(o.Node, t.node); ok {
				return bad("%s would clash with node %s's daemon %s", t.node, o.Node, n)
			}
		}
	}
	// Which of the module daemons exist is known once the node claims.
	names = names[:1]
	s.pruneJoinsLocked()
	for _, o := range s.joins {
		if o.node == t.node {
			return bad("a join command for %s is already waiting; use it or wait until it expires", t.node)
		}
		if n, ok := sharedPartName(o.node, t.node); ok {
			return bad("%s would clash with the waiting join of %s (daemon %s)", t.node, o.node, n)
		}
	}
	if s.joins == nil {
		s.joins = map[string]*joinTicket{}
	}
	s.joins[token] = &t
	cmd := fmt.Sprintf("%s %s/api/join/%s/install.sh | sudo sh", curlCmd(pin), base, token)
	return types.JoinTicket{Node: t.node, Agents: names, Command: cmd, ExpiresAt: t.expires.UTC().Format(time.RFC3339),
		Insecure: !secure}, nil
}

// curlCmd is the download command of a join: pinned to the master's public
// key when pin is set. The master's own certificate is self-made, so -k
// skips the CA chain check only; curl still refuses a key other than the pin.
func curlCmd(pin string) string {
	if pin == "" {
		return "curl -fsSL"
	}
	return "curl -fsSLk --pinnedpubkey 'sha256//" + pin + "'"
}

// caFingerprint is the hex sha256 of the CA certificate's DER, which a
// joining node compares with the CA its claim brings back.
func caFingerprint(certPEM []byte) (string, error) {
	b, _ := pem.Decode(certPEM)
	if b == nil {
		return "", errors.New("this master's CA certificate is not PEM")
	}
	sum := sha256.Sum256(b.Bytes)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Service) pruneJoinsLocked() {
	now := s.d.Now()
	for k, t := range s.joins {
		if !now.Before(t.expires) {
			delete(s.joins, k)
		}
	}
}

// ticket returns a live ticket; ErrNotFound for an unknown, used or expired
// token.
func (s *Service) ticket(token string) (joinTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneJoinsLocked()
	t, ok := s.joins[token]
	if !ok {
		return joinTicket{}, ErrJoinGone
	}
	return *t, nil
}

// JoinScript is the install script a join command pipes into sh.
func (s *Service) JoinScript(token, base string) (string, error) {
	t, err := s.ticket(token)
	if err != nil {
		return "", err
	}
	if t.update {
		return "", ErrJoinGone // an update ticket only downloads programs
	}
	if !baseRe.MatchString(base) {
		return "", fmt.Errorf("%w: bad master address %q", ErrInvalid, base)
	}
	ca, err := caFingerprint(s.ca.CertPEM)
	if err != nil {
		return "", err
	}
	pin := t.pin
	if !strings.HasPrefix(base, "https://") {
		pin = ""
	}
	return renderScript(base, token, t.node, pin, ca), nil
}

// JoinSums is the hex sha256 of every node program this master holds, by
// "<unit>/<arch>", for a live token: a joining node checks each download
// against it.
func (s *Service) JoinSums(token string) (map[string]string, error) {
	if _, err := s.ticket(token); err != nil {
		return nil, err
	}
	if s.d.NodeBinary == nil {
		return nil, fmt.Errorf("this master has no node programs")
	}
	out := map[string]string{}
	for _, part := range sortedParts(unitOf) {
		for _, arch := range Archs {
			path, err := s.d.NodeBinary(unitOf[part], arch)
			if err != nil {
				continue // not built for that CPU
			}
			sum, err := fileSum(path)
			if err != nil {
				continue
			}
			out[unitOf[part]+"/"+arch] = sum
		}
	}
	return out, nil
}

// sortedParts lists a part map's keys: core first, then the modules by name.
func sortedParts(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i] == CoreModule) != (out[j] == CoreModule) {
			return out[i] == CoreModule
		}
		return out[i] < out[j]
	})
	return out
}

// NodeUninstall is the command that removes a whole joined instance from its
// machine: every daemon unit in names, and RemoteDir, which holds their
// programs, keys and data.
func NodeUninstall(names []string) string {
	units := make([]string, 0, len(names))
	files := make([]string, 0, len(names))
	for _, n := range names {
		units = append(units, UnitPrefix+n)
		files = append(files, "/etc/systemd/system/"+UnitPrefix+n+".service")
	}
	return fmt.Sprintf("sudo systemctl disable --now %s && sudo rm -f %s && sudo rm -rf %s && sudo systemctl daemon-reload",
		strings.Join(units, " "), strings.Join(files, " "), RemoteDir)
}

// renderScript downloads cortex-core for this machine's CPU, checks it
// against the master's sums, and hands over to `cortex-core join`, which
// detects the node's modules and fetches their programs itself. Every
// download is pinned to pin when set; caSHA256 is the CA the claim must
// bring back.
func renderScript(base, token, nodeName, pin, caSHA256 string) string {
	const core = "cortex-core"
	curl := curlCmd(pin)
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("#!/bin/sh")
	w("# Cortex: joins this machine to the master at %s as node %s.", base, nodeName)
	w("# Installs %s (as a node: [node] master = false) and the modules it detects", core)
	w("# under %s, as systemd units cortex-agent-*.", RemoteDir)
	w("set -eu")
	w("MASTER='%s'", base)
	w("TOKEN='%s'", token)
	w("DIR='%s'", RemoteDir)
	w("PIN='%s'", pin)
	w("CA_SHA256='%s'", caSHA256)
	w(`[ "$(id -u)" = 0 ] || { echo "cortex: run this as root (... | sudo sh)" >&2; exit 1; }`)
	w(`command -v systemctl >/dev/null 2>&1 || { echo "cortex: this machine has no systemd" >&2; exit 1; }`)
	w(`command -v sha256sum >/dev/null 2>&1 || { echo "cortex: this machine has no sha256sum" >&2; exit 1; }`)
	w(`case "$(uname -m)" in`)
	w(`  x86_64|amd64) ARCH=amd64 ;;`)
	w(`  aarch64|arm64) ARCH=arm64 ;;`)
	w(`  *) echo "cortex: no Cortex build for CPU $(uname -m)" >&2; exit 1 ;;`)
	w(`esac`)
	w(`mkdir -p "$DIR"`)
	w(`SUMS=$(%s "$MASTER/api/join/$TOKEN/sums")`, curl)
	w(`SUM=$(printf '%%s' "$SUMS" | tr ',{}' '\n\n\n' | sed -n "s|^ *\"%s/$ARCH\": *\"\([0-9a-f]\{64\}\)\" *\$|\1|p")`, core)
	w(`[ -n "$SUM" ] || { echo "cortex: the master announced no checksum for %s/$ARCH" >&2; exit 1; }`, core)
	w(`echo "cortex: downloading %s for $ARCH"`, core)
	w(`%s "$MASTER/api/join/$TOKEN/bin/%s/$ARCH" -o "$DIR/.%s.new"`, curl, core, core)
	w(`echo "$SUM  $DIR/.%s.new" | sha256sum -c - >/dev/null 2>&1 || { rm -f "$DIR/.%s.new"; echo "cortex: program %s: checksum mismatch" >&2; exit 1; }`, core, core, core)
	w(`chmod 755 "$DIR/.%s.new"`, core)
	w(`mv -f "$DIR/.%s.new" "$DIR/%s"`, core, core)
	w(`exec "$DIR/%s" join -master "$MASTER" -token "$TOKEN" -dir "$DIR" -pin "$PIN" -ca-sha256 "$CA_SHA256"`, core)
	return b.String()
}

// JoinBinary is the path of unit's program for arch, for a live token.
func (s *Service) JoinBinary(token, unit, arch string) (string, error) {
	if _, err := s.ticket(token); err != nil {
		return "", err
	}
	ok := false
	for _, u := range unitOf {
		ok = ok || u == unit
	}
	if !ok {
		return "", fmt.Errorf("%w: %s is not part of this join", ErrInvalid, unit)
	}
	if s.d.NodeBinary == nil {
		return "", fmt.Errorf("this master has no node programs")
	}
	return s.d.NodeBinary(unit, arch)
}

// ClaimJoin spends token: it signs the node's certificate requests for the
// address the claim came from (ip) and records its daemons.
func (s *Service) ClaimJoin(ctx context.Context, token, ip string, claim types.JoinClaim) (types.JoinBundle, error) {
	if net.ParseIP(ip) == nil {
		return types.JoinBundle{}, fmt.Errorf("%w: no client address", ErrInvalid)
	}
	s.mu.Lock()
	s.pruneJoinsLocked()
	t, ok := s.joins[token]
	if !ok {
		s.mu.Unlock()
		return types.JoinBundle{}, ErrJoinGone
	}
	delete(s.joins, token) // one claim, even a failed one: a new command is cheap
	s.mu.Unlock()
	if t.update {
		return types.JoinBundle{}, ErrJoinGone
	}

	// The parts are what the node detected and claimed: its core always,
	// plus one daemon per module it found.
	for c := range claim.CSRs {
		if unitOf[c] == "" {
			return types.JoinBundle{}, fmt.Errorf("%w: unknown module %q", ErrInvalid, c)
		}
	}
	if _, ok := claim.CSRs[CoreModule]; !ok {
		return types.JoinBundle{}, fmt.Errorf("%w: no certificate request for the node's core", ErrInvalid)
	}
	out := types.JoinBundle{Node: t.node, CA: string(s.ca.CertPEM)}
	var agents []Agent
	for _, c := range sortedParts(claimParts(claim)) {
		name := daemonName(t.node, c)
		cert, err := s.ca.SignCSR([]byte(claim.CSRs[c]), name, []string{ip})
		if err != nil {
			return types.JoinBundle{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		// The core exports no module; it owns the host baseline, so the
		// module daemons beside it run -baseline=false.
		caps := []string{}
		if c != CoreModule {
			caps = []string{c}
		}
		a := Agent{Name: name, Node: t.node, Host: ip, Port: t.port + portOffset[c], Capabilities: caps, Joined: true}
		agents = append(agents, a)
		out.Daemons = append(out.Daemons, types.JoinDaemon{Name: name, Capability: c, Unit: unitOf[c], Port: a.Port,
			Baseline: c == CoreModule, Cert: string(cert)})
	}

	s.mu.Lock()
	for _, a := range agents {
		for _, o := range s.st.Agents {
			if o.Name == a.Name || o.Address() == a.Address() {
				s.mu.Unlock()
				return types.JoinBundle{}, fmt.Errorf("%w: %s or %s is already linked", ErrInvalid, a.Name, a.Address())
			}
		}
	}
	now := s.d.Now().UTC().Format(time.RFC3339)
	for i := range agents {
		agents[i].LinkedAt = now
		s.st.Agents = append(s.st.Agents, agents[i])
		s.connectLocked(agents[i])
	}
	err := s.saveLocked()
	s.mu.Unlock()
	for _, a := range agents {
		log.Printf("cluster: node %s joined: agent %s at %s (modules: %s)", t.node, a.Name, a.Address(), strings.Join(a.Capabilities, ", "))
		go s.pollOne(context.Background(), a.Name)
	}
	s.changed()
	return out, err
}

// claimParts is the set of parts a claim asks certificates for.
func claimParts(c types.JoinClaim) map[string]string {
	out := map[string]string{}
	for k := range c.CSRs {
		out[k] = unitOf[k]
	}
	return out
}
