// internal/moves/talk.go - asking a machine, and carrying a copy from one to
// the other. The master keeps none of it.
package moves

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/containers"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

const base = "/api/containers/move"

// askTimeout bounds one question. Stopping a stack can take minutes.
const askTimeout = 6 * time.Minute

// away is a machine that does not answer; refusal is its answer "no".
type away struct{ text string }

func (e away) Error() string { return e.text }

type refusal struct {
	text string
	code int
}

func (e refusal) Error() string { return e.text }

var errBusy = errors.New("another change of this stack is still running")

func lost(err error) bool {
	var a away
	return errors.As(err, &a)
}

func (s *Service) daemon(name string) (*rpc.Client, error) {
	cl, info, online := s.c.Daemon(name)
	switch {
	case info == nil:
		return nil, refusal{"no machine named " + name, http.StatusNotFound}
	case !online:
		return nil, away{s.host(name) + " does not answer"}
	}
	return cl, nil
}

// ask runs one request on a machine's containers module.
func (s *Service) ask(ctx context.Context, name, method, path string, in, out any) error {
	cl, err := s.daemon(name)
	if err != nil {
		return err
	}
	req := &rpc.CallRequest{Method: method, Path: base + path, From: "127.0.0.1"}
	if in != nil {
		if req.Body, err = json.Marshal(in); err != nil {
			return err
		}
		req.ContentType = "application/json"
	}
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	rep, err := cl.Call(ctx, req)
	if err != nil {
		return away{s.host(name) + " does not answer: " + status.Convert(err).Message()}
	}
	switch {
	case rep.Status == http.StatusOK && out == nil:
		return nil
	case rep.Status == http.StatusOK:
		return json.Unmarshal(rep.Body, out)
	case rep.Status == http.StatusLocked:
		return errBusy
	}
	var b struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(rep.Body, &b) != nil || b.Error == "" {
		if rep.Status == http.StatusNotFound {
			return s.old(name)
		}
		b.Error = http.StatusText(rep.Status)
	}
	if rep.Status == http.StatusNotFound && b.Error == "invalid container id" {
		return s.old(name)
	}
	return refusal{b.Error, rep.Status}
}

func (s *Service) old(name string) error {
	return refusal{"The Cortex on " + s.host(name) + " is too old to move stacks: update it on the Nodes page.", http.StatusNotImplemented}
}

// copies runs the copies want picks, one after the other.
func (s *Service) copies(ctx context.Context, m *move, want func(types.MoveCopy) bool) error {
	for i := range m.Copies {
		if !want(m.Copies[i]) {
			continue
		}
		if err := s.copy(ctx, m, i); err != nil {
			return err
		}
		s.change(m, func() { m.Copies[i].Once, m.Copies[i].Pct, m.Copies[i].Rate, m.Copies[i].Left = true, 100, "", "" })
	}
	return nil
}

// copy joins the source's rsync to the target's.
func (s *Service) copy(ctx context.Context, m *move, i int) error {
	source := url.QueryEscape(m.Copies[i].Source)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	m.Copies[i].Pct, m.Copies[i].Bytes = 0, 0
	s.mu.Unlock()
	dial := func(name, path string) (rpc.AttachStream, error) {
		cl, err := s.daemon(name)
		if err != nil {
			return nil, err
		}
		st, err := cl.Attach(ctx)
		if err == nil {
			err = st.Send(&rpc.AttachFrame{Path: base + path, From: "127.0.0.1"})
		}
		if err != nil {
			return nil, away{s.host(name) + " does not answer: " + status.Convert(err).Message()}
		}
		return st, nil
	}
	to, err := dial(m.To, "/receive?id="+m.ID+"&source="+source)
	if err != nil {
		return err
	}
	from, err := dial(m.From, "/send?source="+source)
	if err != nil {
		return err
	}
	progress := func(p containers.CopyProgress) {
		s.mu.Lock()
		defer s.mu.Unlock()
		c := &m.Copies[i]
		c.Bytes, c.Pct, c.Rate, c.Left = p.Bytes, p.Pct, p.Rate, p.Left
	}
	// The target's word counts first: when it fails, the source only sees
	// the line go dead.
	there, here := make(chan error, 1), make(chan error, 1)
	go func() { there <- carry(to, from, s.host(m.To), nil) }()
	go func() { here <- carry(from, to, s.host(m.From), progress) }()
	select {
	case err := <-there:
		if err != nil {
			return err
		}
		return <-here
	case err := <-here:
		if err == nil {
			return nil
		}
		// Why the target ended is on its way, if it did.
		select {
		case other := <-there:
			if other != nil && !lost(other) {
				return other
			}
		case <-time.After(time.Second):
		}
		return err
	}
}

// carry passes on what a says to b until a ends, and says how it ended. host
// is a's, for people.
func carry(a, b rpc.AttachStream, host string, progress func(containers.CopyProgress)) error {
	for {
		f, err := a.Recv()
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case status.Code(err) == codes.Unimplemented:
			return refusal{host + ": " + status.Convert(err).Message(), http.StatusNotImplemented}
		case err != nil:
			return away{"The connection to " + host + " was lost: " + status.Convert(err).Message()}
		case f.End != "":
			return refusal{host + ": " + f.End, http.StatusConflict}
		}
		if progress != nil && f.Note != nil {
			var n containers.CopyNote
			if json.Unmarshal(f.Note, &n) == nil && n.At != nil {
				progress(*n.At)
				continue
			}
		}
		if err := b.Send(f); err != nil && !errors.Is(err, io.EOF) {
			return away{"The connection was lost: " + status.Convert(err).Message()}
		}
	}
}
