package rpc_test

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cortex/api/pkg/shared/pki"
	"cortex/api/pkg/shared/rpc"
)

// fake answers as the agent named name.
type fake struct{ name string }

func (f fake) Hello(context.Context, *rpc.HelloRequest) (*rpc.HelloReply, error) {
	return &rpc.HelloReply{Node: f.name}, nil
}
func (f fake) Status(context.Context, *rpc.StatusRequest) (*rpc.StatusReply, error) {
	return &rpc.StatusReply{Node: f.name}, nil
}
func (f fake) Call(_ context.Context, in *rpc.CallRequest) (*rpc.CallReply, error) {
	return &rpc.CallReply{Status: 200, Body: []byte(f.name + " " + in.Method + " " + in.Path)}, nil
}

// Attach says back what it is told, with its own name.
func (f fake) Attach(s rpc.AttachStream) error {
	for {
		in, err := s.Recv()
		if err != nil {
			return err
		}
		if err := s.Send(&rpc.AttachFrame{Data: []byte(f.name + ":" + string(in.Data))}); err != nil {
			return err
		}
	}
}

func (f fake) Stream(in *rpc.CallRequest, s rpc.StreamSender) error {
	for _, d := range []string{f.name, in.Path} {
		if err := s.Send(&rpc.StreamChunk{Status: 200, Data: []byte(d)}); err != nil {
			return err
		}
	}
	return nil
}

type rig struct {
	dir    string
	ca     *pki.CA
	core   string // the core's address
	module string // the module's address
}

func (r *rig) certs(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(r.dir, name)
	if err := r.ca.EnsureNode(dir, name, []string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (r *rig) serve(t *testing.T, name string, opts ...rpc.ServerOption) string {
	t.Helper()
	pair, pool, err := pki.Load(r.certs(t, name))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := rpc.NewServer(pki.ServerConfig(pair, pool), fake{name}, opts...)
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(s.Stop)
	return ln.Addr().String()
}

func (r *rig) dial(t *testing.T, as, addr, server, part string) *rpc.Client {
	t.Helper()
	pair, pool, err := pki.Load(r.certs(t, as))
	if err != nil {
		t.Fatal(err)
	}
	cl, err := rpc.DialPart(addr, pki.ClientConfig(pair, pool, server), part)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

// newRig runs node opi5: a module opi5-storage that lets its core in, and
// the core relaying opi5-storage to it.
func newRig(t *testing.T) *rig {
	ca, err := pki.EnsureCA(filepath.Join(t.TempDir(), "ca"))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{dir: t.TempDir(), ca: ca}
	r.module = r.serve(t, "opi5-storage", rpc.AllowPeers("opi5"))
	toModule := r.dial(t, "opi5", r.module, "opi5-storage", "")
	r.core = r.serve(t, "opi5", rpc.Relay(func(part string) (*rpc.Client, error) {
		if part != "opi5-storage" {
			return nil, errors.New("not a module of node opi5")
		}
		return toModule, nil
	}))
	return r
}

func streamed(t *testing.T, cl *rpc.Client, ctx context.Context) (string, error) {
	t.Helper()
	rs, err := cl.Stream(ctx, &rpc.CallRequest{Method: "GET", Path: "/api/x/stream"})
	if err != nil {
		return "", err
	}
	var got []string
	for {
		ch, err := rs.Recv()
		if errors.Is(err, io.EOF) {
			return strings.Join(got, " "), nil
		}
		if err != nil {
			return strings.Join(got, " "), err
		}
		got = append(got, string(ch.Data))
	}
}

func TestRelay(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		given, when, then string
		as, addr, server  string
		part              string
		want, wantErr     string
	}{
		{given: "the master dialing the core for its module", when: "it calls", then: "the module answers through the core",
			as: rpc.MasterName, addr: "core", server: "opi5", part: "opi5-storage", want: "opi5-storage"},
		{given: "the master dialing the core with no part", when: "it calls", then: "the core answers for itself",
			as: rpc.MasterName, addr: "core", server: "opi5", want: "opi5"},
		{given: "the master naming a module the node does not have", when: "it calls", then: "the core refuses it",
			as: rpc.MasterName, addr: "core", server: "opi5", part: "opi5-network", wantErr: "not a module of node opi5"},
		{given: "the node's own core dialing the module", when: "it calls", then: "the module lets it in",
			as: "opi5", addr: "module", server: "opi5-storage", want: "opi5-storage"},
		{given: "another node dialing the module", when: "it calls", then: "the module refuses it",
			as: "other", addr: "module", server: "opi5-storage", wantErr: "only the master may call an agent"},
		{given: "another node dialing the core for its module", when: "it calls", then: "the core refuses it before relaying",
			as: "other", addr: "core", server: "opi5", part: "opi5-storage", wantErr: "only the master may call an agent"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			addr := r.core
			if c.addr == "module" {
				addr = r.module
			}
			cl := r.dial(t, c.as, addr, c.server, c.part)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			check := func(what, got string, err error) {
				t.Helper()
				if c.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), c.wantErr) {
						t.Fatalf("%s: err %v, want %q", what, err, c.wantErr)
					}
					return
				}
				if err != nil || got != c.want {
					t.Fatalf("%s: got %q, %v; want %q", what, got, err, c.want)
				}
			}
			h, err := cl.Hello(ctx, &rpc.HelloRequest{Master: rpc.MasterName})
			check("Hello", nodeOf(h), err)
			st, err := cl.Status(ctx)
			check("Status", func() string {
				if st == nil {
					return ""
				}
				return st.Node
			}(), err)
			rep, err := cl.Call(ctx, &rpc.CallRequest{Method: "POST", Path: "/api/pools?x=1"})
			body := ""
			if rep != nil {
				body, _, _ = strings.Cut(string(rep.Body), " ")
				if err == nil && string(rep.Body) != c.want+" POST /api/pools?x=1" {
					t.Fatalf("Call body %q", rep.Body)
				}
			}
			check("Call", body, err)
			s, err := streamed(t, cl, ctx)
			if c.wantErr == "" && s != c.want+" /api/x/stream" {
				t.Fatalf("Stream got %q, %v", s, err)
			}
			if c.wantErr != "" {
				check("Stream", "", err)
			}
		})
	}
}

func nodeOf(h *rpc.HelloReply) string {
	if h == nil {
		return ""
	}
	return h.Node
}

func TestRelayAttach(t *testing.T) {
	r := newRig(t)
	cl := r.dial(t, rpc.MasterName, r.core, "opi5", "opi5-storage")
	ctx, cancel := context.WithCancel(t.Context())
	st, err := cl.Attach(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, say := range []string{"one", "two"} {
		if err := st.Send(&rpc.AttachFrame{Data: []byte(say)}); err != nil {
			t.Fatal(err)
		}
		if f, err := st.Recv(); err != nil || string(f.Data) != "opi5-storage:"+say {
			t.Fatalf("heard %v, %v", f, err)
		}
	}
	cancel()
	if _, err := st.Recv(); err == nil {
		t.Error("the call goes on after the caller hung up")
	}
}
