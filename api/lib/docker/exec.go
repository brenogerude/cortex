// lib/docker - running a command in a container with a terminal (exec).
package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// Terminal is a command running in a container, with its terminal. Closing
// it closes the connection only: the engine lets the command run on.
type Terminal struct {
	io.ReadWriteCloser
	c  *Client
	id string
}

// post sends a JSON body; upgrade asks for the raw connection.
func (c *Client) post(ctx context.Context, path string, body any, upgrade bool) (*http.Response, error) {
	p, err := c.prefix(ctx)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker"+p+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if upgrade {
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "tcp")
	}
	return c.send(req)
}

// Exec prepares argv in container id, as user ("": the container's own),
// and gives its exec id.
func (c *Client) Exec(ctx context.Context, id, user string, argv []string, tty bool) (string, error) {
	res, err := c.post(ctx, "/containers/"+url.PathEscape(id)+"/exec", map[string]any{
		"AttachStdin": tty, "AttachStdout": true, "AttachStderr": true, "Tty": tty,
		"User": user, "Env": []string{"TERM=xterm-256color"}, "Cmd": argv,
	}, false)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		ID string `json:"Id"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out)
	return out.ID, err
}

// Open starts argv in container id with a terminal of cols by rows.
func (c *Client) Open(ctx context.Context, id, user string, argv []string, cols, rows int) (*Terminal, error) {
	ex, err := c.Exec(ctx, id, user, argv, true)
	if err != nil {
		return nil, err
	}
	res, err := c.post(ctx, "/exec/"+url.PathEscape(ex)+"/start", map[string]any{"Tty": true, "ConsoleSize": []int{rows, cols}}, true)
	if err != nil {
		return nil, err
	}
	rw, ok := res.Body.(io.ReadWriteCloser)
	if !ok {
		res.Body.Close()
		return nil, errors.New("Docker did not open the terminal")
	}
	return &Terminal{ReadWriteCloser: rw, c: c, id: ex}, nil
}

// Run runs argv in container id to its end and drops what it prints.
func (c *Client) Run(ctx context.Context, id, user string, argv []string) error {
	ex, err := c.Exec(ctx, id, user, argv, false)
	if err != nil {
		return err
	}
	res, err := c.post(ctx, "/exec/"+url.PathEscape(ex)+"/start", map[string]any{}, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

// Output runs argv in container id to its end: what it printed, and its exit
// code.
func (c *Client) Output(ctx context.Context, id, user string, argv []string) (string, int, error) {
	ex, err := c.Exec(ctx, id, user, argv, false)
	if err != nil {
		return "", 0, err
	}
	res, err := c.post(ctx, "/exec/"+url.PathEscape(ex)+"/start", map[string]any{}, false)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	out, err := unframe(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return out, 0, err
	}
	var v struct {
		ExitCode int `json:"ExitCode"`
	}
	err = c.versioned(ctx, "/exec/"+url.PathEscape(ex)+"/json", nil, &v)
	return out, v.ExitCode, err
}

// unframe reads the engine's frames as one text.
func unframe(r io.Reader) (string, error) {
	var out bytes.Buffer
	var head [8]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				err = nil
			}
			return out.String(), err
		}
		if _, err := io.CopyN(&out, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return out.String(), err
		}
	}
}

// Resize tells the command its terminal's new size.
func (t *Terminal) Resize(ctx context.Context, cols, rows int) error {
	res, err := t.c.open(ctx, http.MethodPost, "/exec/"+url.PathEscape(t.id)+"/resize",
		url.Values{"w": {strconv.Itoa(cols)}, "h": {strconv.Itoa(rows)}})
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// Running reports whether the command still runs.
func (t *Terminal) Running(ctx context.Context) (bool, error) {
	var v struct {
		Running bool `json:"Running"`
	}
	err := t.c.versioned(ctx, "/exec/"+url.PathEscape(t.id)+"/json", nil, &v)
	return v.Running, err
}
