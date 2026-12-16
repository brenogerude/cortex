// internal/cluster/attach.go - a browser's WebSocket carried to a daemon: the
// terminal of a container.
package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"cortex/api/internal/auth"
	"cortex/api/internal/types"
	"cortex/api/pkg/shared/rpc"
)

const (
	// pingEvery keeps the socket alive through proxies that drop a quiet one
	// (Cloudflare: 100s) and finds a browser that vanished.
	pingEvery = 25 * time.Second
	// pasteMax is the largest message a browser may send.
	pasteMax = 1 << 20
)

// attach joins the browser's WebSocket to an Attach call on the daemon.
// Binary messages are the terminal's bytes; text ones are
// types.TerminalMessage: the size from the browser, the end from here. The
// session and the Origin were checked before (httpapi); a session that ends
// later ends this too.
func attach(c *gin.Context, cl *rpc.Client, agent string) {
	ws, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return // Accept answered
	}
	defer ws.CloseNow()
	ws.SetReadLimit(pasteMax)
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(c.Request.Context()))
	defer cancel(nil)

	end := carry(ctx, cancel, ws, cl, rpc.AttachFrame{Path: stripNode(c.Request.URL), From: c.ClientIP()}, auth.Alive(c))
	if status.Code(end) == codes.Unimplemented {
		end = errors.New("The Cortex on " + agent + " is too old for a terminal: update it on the Nodes page.")
	}
	if cause := context.Cause(ctx); cause != nil {
		end = cause
	}
	b, _ := json.Marshal(types.TerminalMessage{End: end.Error()})
	last, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer done()
	if ws.Write(last, websocket.MessageText, b) == nil {
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}
}

var errLeft = errors.New("The browser left.")

// carry moves frames both ways until one side ends, and says why.
func carry(ctx context.Context, cancel context.CancelCauseFunc, ws *websocket.Conn, cl *rpc.Client, first rpc.AttachFrame, alive func() bool) error {
	st, err := cl.Attach(ctx)
	if err != nil {
		return err
	}
	if err := st.Send(&first); err != nil {
		return err
	}
	go func() {
		for {
			kind, b, err := ws.Read(ctx)
			if err != nil {
				cancel(errLeft)
				return
			}
			f := &rpc.AttachFrame{Data: b}
			if kind == websocket.MessageText {
				var m types.TerminalMessage
				if json.Unmarshal(b, &m) != nil {
					continue
				}
				f = &rpc.AttachFrame{Cols: m.Cols, Rows: m.Rows}
			}
			if st.Send(f) != nil {
				return // Recv below has the reason
			}
		}
	}()
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if !alive() {
				cancel(errors.New("You were signed out."))
				return
			}
			p, done := context.WithTimeout(ctx, pingEvery/2)
			err := ws.Ping(p)
			done()
			if err != nil {
				cancel(errLeft)
				return
			}
		}
	}()
	for {
		f, err := st.Recv()
		if err != nil {
			if s, ok := status.FromError(err); ok && s.Code() != codes.Unimplemented {
				return errors.New("The connection to the machine was lost: " + s.Message())
			}
			return err
		}
		if f.End != "" {
			return errors.New(f.End)
		}
		if err := ws.Write(ctx, websocket.MessageBinary, f.Data); err != nil {
			return errLeft
		}
	}
}
