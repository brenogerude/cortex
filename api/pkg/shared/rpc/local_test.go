package rpc_test

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cortex/api/pkg/shared/pki"
	"cortex/api/pkg/shared/rpc"
)

// echo answers Call with the body it was sent, so a large body crosses the
// wire both ways.
type echo struct{ fake }

func (echo) Call(_ context.Context, in *rpc.CallRequest) (*rpc.CallReply, error) {
	return &rpc.CallReply{Status: 200, Body: in.Body}, nil
}

// sockDir is a short directory for a unix socket: t.TempDir on macOS can
// exceed the ~104-byte sun_path limit.
func sockDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "rpc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func serveLocal(t *testing.T, path string, srv rpc.AgentServer) *rpc.Client {
	t.Helper()
	ln, err := rpc.ListenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	s := rpc.NewLocalServer(srv)
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(s.Stop)
	cl, err := rpc.DialLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func serveTLS(t *testing.T, srv rpc.AgentServer) *rpc.Client {
	t.Helper()
	ca, err := pki.EnsureCA(filepath.Join(t.TempDir(), "ca"))
	if err != nil {
		t.Fatal(err)
	}
	certs := func(name string) string {
		dir := filepath.Join(t.TempDir(), name)
		if err := ca.EnsureNode(dir, name, []string{"127.0.0.1"}); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	pair, pool, err := pki.Load(certs("opi5"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := rpc.NewServer(pki.ServerConfig(pair, pool), srv)
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(s.Stop)
	mpair, mpool, err := pki.Load(certs(rpc.MasterName))
	if err != nil {
		t.Fatal(err)
	}
	cl, err := rpc.Dial(ln.Addr().String(), pki.ClientConfig(mpair, mpool, "opi5"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestLocalRoundTrip(t *testing.T) {
	cl := serveLocal(t, filepath.Join(sockDir(t), "run", "x.sock"), fake{"opi5"})
	cases := []struct {
		given, when, then string
		run               func(context.Context) (string, error)
		want              string
	}{
		{given: "a local server", when: "Hello is called", then: "the agent names itself",
			run: func(ctx context.Context) (string, error) {
				h, err := cl.Hello(ctx, &rpc.HelloRequest{})
				return nodeOf(h), err
			}, want: "opi5"},
		{given: "a local server", when: "Status is called", then: "the agent names itself",
			run: func(ctx context.Context) (string, error) {
				st, err := cl.Status(ctx)
				if st == nil {
					return "", err
				}
				return st.Node, err
			}, want: "opi5"},
		{given: "a local server", when: "Call is called", then: "the handler's body comes back",
			run: func(ctx context.Context) (string, error) {
				rep, err := cl.Call(ctx, &rpc.CallRequest{Method: "GET", Path: "/api/x"})
				if rep == nil {
					return "", err
				}
				return string(rep.Body), err
			}, want: "opi5 GET /api/x"},
		{given: "a local server", when: "Stream is called", then: "every chunk arrives in order",
			run:  func(ctx context.Context) (string, error) { return streamed(t, cl, ctx) },
			want: "opi5 /api/x/stream"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			got, err := c.run(ctx5(t))
			if err != nil || got != c.want {
				t.Fatalf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestLocalSocketModes(t *testing.T) {
	dir := filepath.Join(sockDir(t), "run")
	// An existing, too-open directory is tightened, not only a new one.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "x.sock")
	serveLocal(t, path, fake{"opi5"})
	cases := []struct {
		given, when, then string
		path              string
		want              os.FileMode
	}{
		{given: "a socket directory", when: "ListenLocal opens the socket", then: "only the owner may enter it",
			path: dir, want: 0o700},
		{given: "the socket", when: "ListenLocal opens it", then: "only the owner may connect",
			path: path, want: 0o600},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			fi, err := os.Stat(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got != c.want {
				t.Fatalf("mode %o, want %o", got, c.want)
			}
		})
	}
}

func TestLocalReplacesStaleSocket(t *testing.T) {
	cases := []struct {
		given, when, then string
		leftover          bool
	}{
		{given: "a file left at the socket path", when: "ListenLocal runs", then: "it listens and answers",
			leftover: true},
		{given: "no file at the socket path", when: "ListenLocal runs", then: "it listens and answers"},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			path := filepath.Join(sockDir(t), "run", "x.sock")
			if c.leftover {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cl := serveLocal(t, path, fake{"opi5"})
			h, err := cl.Hello(ctx5(t), &rpc.HelloRequest{})
			if err != nil || nodeOf(h) != "opi5" {
				t.Fatalf("Hello got %q, %v", nodeOf(h), err)
			}
		})
	}
}

func TestLargeMessage(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), (10<<20)/16)
	cases := []struct {
		given, when, then string
		client            func(*testing.T) *rpc.Client
	}{
		{given: "a local server", when: "a 10 MiB body is sent", then: "it comes back whole",
			client: func(t *testing.T) *rpc.Client {
				return serveLocal(t, filepath.Join(sockDir(t), "run", "x.sock"), echo{fake{"opi5"}})
			}},
		{given: "an mTLS server", when: "a 10 MiB body is sent", then: "it comes back whole",
			client: func(t *testing.T) *rpc.Client { return serveTLS(t, echo{fake{"opi5"}}) }},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN "+c.when+" -> THEN "+c.then, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			rep, err := c.client(t).Call(ctx, &rpc.CallRequest{Method: "PUT", Path: "/api/x", Body: body})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(rep.Body, body) {
				t.Fatalf("body %d bytes, want %d", len(rep.Body), len(body))
			}
		})
	}
}
