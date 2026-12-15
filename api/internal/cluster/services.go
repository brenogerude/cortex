// internal/cluster/services.go - adding and removing one module daemon of an
// instance, without unlinking it. On the master's own host the daemon is a
// systemd unit beside the core (Deps.Unit turns it on or off). On a joined
// node the master asks the node's core over the mutual-TLS channel it already
// has: for a key and certificate request (the key never leaves the node),
// then to install the program with the signed certificate, or to remove it.
package cluster

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/types"
	"cortex/api/pkg/shared/node"
	"cortex/api/pkg/shared/rpc"
)

// Routes of a joined node's core, served only on its mutual-TLS engine.
const (
	CSRPath     = "/api/node/csr"     // POST types.NodeCSRRequest -> types.NodeCSRReply
	ModulesPath = "/api/node/modules" // POST types.NodeModuleRequest; DELETE ModulesPath/<daemon>
)

// moduleTimeout bounds a node's download and start of one module.
const moduleTimeout = 3 * time.Minute

// Modules are the modules an instance can serve beside its core.
var Modules = []string{string(node.Containers), string(node.Network), string(node.Storage)}

// missingModules is Modules less the ones in have.
func missingModules(have []string) []string {
	out := []string{}
	for _, m := range Modules {
		found := false
		for _, h := range have {
			found = found || h == m
		}
		if !found {
			out = append(out, m)
		}
	}
	return out
}

// isLocal reports whether node names the master's own host.
func isLocal(node string) bool { return node == "" || node == rpc.LocalNode }

// RemoveService removes one module daemon (agent name) from instance node
// ("local": the master's host). It stops there and leaves the cluster; the
// instance keeps its core and its other modules. A node's core is removed
// only with the whole instance (UnlinkNode).
func (s *Service) RemoveService(ctx context.Context, nodeName, name string) (types.AgentsData, error) {
	s.mu.Lock()
	var a Agent
	found := false
	for _, x := range s.st.Agents {
		if x.Name == name {
			a, found = x, true
		}
	}
	s.mu.Unlock()
	if !found || (isLocal(nodeName) != (a.Daemon != "")) || (!isLocal(nodeName) && nodeOf(a) != nodeName) {
		return types.AgentsData{}, ErrNotFound
	}
	if a.Daemon != "" {
		if s.d.Unit == nil {
			return types.AgentsData{}, fmt.Errorf("%w: this master cannot turn units off", ErrInvalid)
		}
		if err := s.d.Unit(ctx, a.Daemon, false); err != nil {
			return types.AgentsData{}, fmt.Errorf("turn off %s: %w", a.Daemon, err)
		}
		err := s.forget(name, func() { s.st.Removed = append(s.st.Removed, a) })
		log.Printf("cluster: removed %s (%s) from this host", name, a.Daemon)
		return s.List(), err
	}
	if !a.Joined || a.Name == nodeName {
		return types.AgentsData{}, fmt.Errorf("%w: %s is the core of %s; unlink the whole instance instead", ErrInvalid, name, nodeName)
	}
	cl, err := s.coreClient(nodeName)
	if err != nil {
		return types.AgentsData{}, err
	}
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodDelete, Path: ModulesPath + "/" + name})
	if err != nil {
		return types.AgentsData{}, callErr("remove "+name, err)
	}
	if err := replyErr(rep, http.StatusNoContent); err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: remove %s: %s", ErrInvalid, name, err)
	}
	err = s.forget(name, nil)
	log.Printf("cluster: removed %s from node %s", name, nodeName)
	return s.List(), err
}

// AddService adds module (network, storage, containers) to instance node ("local": the
// master's host). On this host it brings back a daemon removed earlier; on a
// joined node the core installs it with a certificate the master signs. base
// is this master's URL as the browser reached it, where the node downloads
// the program from; pin is the key it serves there ("" when a public
// certificate or plain http needs none).
func (s *Service) AddService(ctx context.Context, nodeName, module, base, pin string) (types.AgentsData, error) {
	known := false
	for _, m := range Modules {
		known = known || m == module
	}
	if !known {
		return types.AgentsData{}, fmt.Errorf("%w: unknown module %q (known: %s)", ErrInvalid, module, strings.Join(Modules, ", "))
	}
	if isLocal(nodeName) {
		return s.addLocal(ctx, module)
	}
	if !baseRe.MatchString(base) {
		return types.AgentsData{}, fmt.Errorf("%w: unusable master address %q", ErrInvalid, base)
	}
	name := daemonName(nodeName, module)
	s.mu.Lock()
	var core Agent
	for _, a := range s.st.Agents {
		if a.Name == name {
			s.mu.Unlock()
			return types.AgentsData{}, fmt.Errorf("%w: %s already serves %s", ErrInvalid, nodeName, module)
		}
		if a.Name == nodeName && a.Joined {
			core = a
		}
	}
	s.mu.Unlock()
	if core.Name == "" {
		return types.AgentsData{}, ErrNotFound
	}
	cl, err := s.coreClient(nodeName)
	if err != nil {
		return types.AgentsData{}, err
	}
	_, info, _ := s.clientFor(nodeName)
	arch := goArch(info.Specs)
	if arch == "" {
		return types.AgentsData{}, fmt.Errorf("%w: %s did not report a CPU Cortex is built for", ErrInvalid, nodeName)
	}
	if s.d.NodeBinary == nil {
		return types.AgentsData{}, fmt.Errorf("%w: this master has no node programs", ErrInvalid)
	}
	path, err := s.d.NodeBinary(unitOf[module], arch)
	if err != nil {
		return types.AgentsData{}, err
	}
	sum, err := fileSum(path)
	if err != nil {
		return types.AgentsData{}, fmt.Errorf("read %s: %w", path, err)
	}

	// 1. The node makes the key; the master signs its request.
	body, _ := json.Marshal(types.NodeCSRRequest{Name: name})
	rep, err := cl.Call(ctx, &rpc.CallRequest{Method: http.MethodPost, Path: CSRPath, ContentType: "application/json", Body: body})
	if err != nil {
		return types.AgentsData{}, callErr("add "+name, err)
	}
	if err := replyErr(rep, http.StatusOK); err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: add %s: %s", ErrInvalid, name, err)
	}
	var csr types.NodeCSRReply
	if err := json.Unmarshal(rep.Body, &csr); err != nil {
		return types.AgentsData{}, fmt.Errorf("add %s: %w", name, err)
	}
	cert, err := s.ca.SignCSR([]byte(csr.CSR), name, []string{core.Host})
	if err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}

	// 2. The node downloads the program and starts the daemon.
	a := Agent{Name: name, Node: nodeName, Host: core.Host, Port: core.Port + portOffset[module], Capabilities: []string{module}, Joined: true}
	token, done, err := s.programTicket(nodeName)
	if err != nil {
		return types.AgentsData{}, err
	}
	defer done()
	body, _ = json.Marshal(types.NodeModuleRequest{Master: base, Pin: pin, Token: token, Arch: arch, SHA256: sum, CA: string(s.ca.CertPEM),
		Daemon: types.JoinDaemon{Name: name, Capability: module, Unit: unitOf[module], Port: a.Port, Cert: string(cert)}})
	cctx, cancel := context.WithTimeout(ctx, moduleTimeout)
	defer cancel()
	rep, err = cl.Call(cctx, &rpc.CallRequest{Method: http.MethodPost, Path: ModulesPath, ContentType: "application/json", Body: body})
	if err != nil {
		return types.AgentsData{}, callErr("add "+name, err)
	}
	if err := replyErr(rep, http.StatusCreated); err != nil {
		return types.AgentsData{}, fmt.Errorf("%w: add %s: %s", ErrInvalid, name, err)
	}

	s.mu.Lock()
	a.LinkedAt = s.d.Now().UTC().Format(time.RFC3339)
	s.st.Agents = append(s.st.Agents, a)
	s.connectLocked(a)
	err = s.saveLocked()
	s.mu.Unlock()
	log.Printf("cluster: node %s now serves %s (agent %s at %s)", nodeName, module, name, a.Address())
	go s.pollOne(context.Background(), name)
	s.changed()
	return s.List(), err
}

// addLocal brings back a daemon of this host removed earlier.
func (s *Service) addLocal(ctx context.Context, module string) (types.AgentsData, error) {
	s.mu.Lock()
	var r Agent
	for _, x := range s.st.Removed {
		if len(x.Capabilities) == 1 && x.Capabilities[0] == module {
			r = x
		}
	}
	s.mu.Unlock()
	if r.Name == "" {
		return types.AgentsData{}, fmt.Errorf("%w: this host has no %s daemon to add (it serves it already, or its program is not installed)", ErrInvalid, module)
	}
	if s.d.Unit == nil {
		return types.AgentsData{}, fmt.Errorf("%w: this master cannot turn units on", ErrInvalid)
	}
	s.mu.Lock()
	kept := s.st.Removed[:0:0]
	for _, x := range s.st.Removed {
		if x.Name != r.Name {
			kept = append(kept, x)
		}
	}
	s.st.Removed = kept
	s.mu.Unlock()
	if err := s.EnsureDaemon(r.Name, r.Daemon, node.Capability(module), r.Port); err != nil {
		return types.AgentsData{}, err
	}
	if err := s.d.Unit(ctx, r.Daemon, true); err != nil {
		return types.AgentsData{}, fmt.Errorf("turn on %s: %w", r.Daemon, err)
	}
	log.Printf("cluster: added %s (%s) back to this host", r.Name, r.Daemon)
	go s.pollOne(context.Background(), r.Name)
	s.changed()
	return s.List(), nil
}

// coreClient is the channel to a joined node's core, refused when the node
// is offline or runs a build too old to take orders.
func (s *Service) coreClient(nodeName string) (*rpc.Client, error) {
	cl, info, ok := s.clientFor(nodeName)
	if !ok {
		return nil, fmt.Errorf("%w: %s is not online", ErrInvalid, nodeName)
	}
	if info.Build == "" {
		return nil, fmt.Errorf("%w: %s runs a Cortex too old for this: unlink it and join it again once", ErrInvalid, nodeName)
	}
	return cl, nil
}

// programTicket mints a one-time ticket that only downloads node programs;
// done withdraws it.
func (s *Service) programTicket(nodeName string) (token string, done func(), err error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	if s.joins == nil {
		s.joins = map[string]*joinTicket{}
	}
	s.joins[token] = &joinTicket{node: nodeName, expires: s.d.Now().Add(JoinTTL), update: true}
	s.mu.Unlock()
	return token, func() {
		s.mu.Lock()
		delete(s.joins, token)
		s.mu.Unlock()
	}, nil
}

// callErr explains a failed call to a joined core: a Cortex built before the
// node routes existed refuses them at its gate (PermissionDenied).
func callErr(what string, err error) error {
	if status.Code(err) == codes.PermissionDenied {
		return fmt.Errorf("%w: %s: it runs a Cortex too old for this: unlink it and join it again once", ErrInvalid, what)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// replyErr is the error of a node's reply that is not want: its JSON error,
// or its status (a Cortex too old for the route answers 404).
func replyErr(rep *rpc.CallReply, want int) error {
	if rep.Status == want {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rep.Body, &e)
	if e.Error == "" {
		e.Error = fmt.Sprintf("it answered %d", rep.Status)
		if rep.Status == http.StatusNotFound {
			e.Error += " (a Cortex too old for this: update it or join it again)"
		}
	}
	return fmt.Errorf("%s", e.Error)
}
