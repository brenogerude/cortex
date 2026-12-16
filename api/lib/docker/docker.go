// lib/docker - a small client for the Docker Engine API over its unix
// socket: plain HTTP and JSON, so the standard library is enough. Only what
// Cortex calls is here.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Socket is where the engine listens.
const Socket = "/var/run/docker.sock"

// maxAPI is the newest API version this client is written against; an older
// engine is spoken to in its own version.
const maxAPI = "1.47"

// maxBody bounds one answer.
const maxBody = 32 << 20

var (
	// ErrDown: nothing answers on the socket.
	ErrDown = errors.New("Docker does not answer")
	// ErrDenied: this user may not open the socket.
	ErrDenied = errors.New("no access to the Docker socket")
	// ErrNotFound: the engine knows no such object.
	ErrNotFound = errors.New("not found")
)

// Dial opens one connection to the engine.
type Dial func(ctx context.Context) (net.Conn, error)

// Unix dials the engine's unix socket at path.
func Unix(path string) Dial {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}
}

// Client talks to one engine.
type Client struct {
	hc *http.Client

	mu  sync.Mutex
	ver Version // filled by the first answer
}

// New is a client dialing with dial.
func New(dial Dial) *Client {
	return &Client{hc: &http.Client{Transport: &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     30 * time.Second,
	}}}
}

// Version is what the engine says about itself. API is the version this
// client speaks with it.
type Version struct {
	Version string `json:"Version"`
	API     string `json:"ApiVersion"`
	Arch    string `json:"Arch"`
}

// Version asks the engine for its version and settles the API version.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var v Version
	if err := c.get(ctx, "/version", nil, &v); err != nil {
		return Version{}, err
	}
	if olderAPI(maxAPI, v.API) {
		v.API = maxAPI
	}
	c.mu.Lock()
	c.ver = v
	c.mu.Unlock()
	return v, nil
}

// olderAPI reports a < b for "major.minor" versions.
func olderAPI(a, b string) bool {
	na, nb := apiNumbers(a), apiNumbers(b)
	return na[0] < nb[0] || na[0] == nb[0] && na[1] < nb[1]
}

func apiNumbers(v string) [2]int {
	major, minor, _ := strings.Cut(v, ".")
	x, _ := strconv.Atoi(major)
	y, _ := strconv.Atoi(minor)
	return [2]int{x, y}
}

// Port is one port of a container; PublicPort 0 is not published.
type Port struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

// Mount is one mount of a container.
type Mount struct {
	Type        string `json:"Type"` // bind, volume, tmpfs, ...
	Name        string `json:"Name"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	RW          bool   `json:"RW"`
}

// Endpoint is a container's place on one network.
type Endpoint struct {
	IPAddress string `json:"IPAddress"`
}

// Container is one entry of the container list.
type Container struct {
	ID         string            `json:"Id"`
	Names      []string          `json:"Names"`
	Image      string            `json:"Image"`
	ImageID    string            `json:"ImageID"`
	State      string            `json:"State"`
	Status     string            `json:"Status"`
	Created    int64             `json:"Created"` // Unix seconds
	Ports      []Port            `json:"Ports"`
	Labels     map[string]string `json:"Labels"`
	Mounts     []Mount           `json:"Mounts"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]Endpoint `json:"Networks"`
	} `json:"NetworkSettings"`
}

// Containers lists every container, running or not.
func (c *Client) Containers(ctx context.Context) ([]Container, error) {
	var out []Container
	err := c.versioned(ctx, "/containers/json", url.Values{"all": {"1"}}, &out)
	return out, err
}

// Inspect is the engine's full record of one container, as it sends it.
func (c *Client) Inspect(ctx context.Context, id string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.versioned(ctx, "/containers/"+url.PathEscape(id)+"/json", nil, &out)
	return out, err
}

// Image is the engine's full record of one image.
func (c *Client) Image(ctx context.Context, ref string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.versioned(ctx, "/images/"+ref+"/json", nil, &out)
	return out, err
}

// Watch calls changed for every event of a container or a network until ctx
// ends or the engine hangs up (then it returns the error).
func (c *Client) Watch(ctx context.Context, changed func()) error {
	q := url.Values{"filters": {`{"type":["container","network"]}`}}
	res, err := c.open(ctx, http.MethodGet, "/events", q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(res.Body)
	for {
		var ev struct {
			Action string `json:"Action"`
		}
		if err := dec.Decode(&ev); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%w: %v", ErrDown, err)
		}
		// Health probes run as execs, every few seconds per container; they
		// change nothing shown.
		if strings.HasPrefix(ev.Action, "exec_") {
			continue
		}
		changed()
	}
}

// versioned is get under the settled API version.
func (c *Client) versioned(ctx context.Context, path string, q url.Values, out any) error {
	p, err := c.prefix(ctx)
	if err != nil {
		return err
	}
	return c.get(ctx, p+path, q, out)
}

func (c *Client) prefix(ctx context.Context) (string, error) {
	c.mu.Lock()
	v := c.ver
	c.mu.Unlock()
	if v.API == "" {
		var err error
		if v, err = c.Version(ctx); err != nil {
			return "", err
		}
	}
	return "/v" + v.API, nil
}

// open sends one request and hands back its open answer.
func (c *Client) open(ctx context.Context, method, path string, q url.Values) (*http.Response, error) {
	p, err := c.prefix(ctx)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, method, p+path, q)
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	res, err := c.do(ctx, http.MethodGet, path, q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out); err != nil {
		return fmt.Errorf("docker %s: %w", path, err)
	}
	return nil
}

// do sends one request and turns the engine's refusals into errors. 304 is
// its "already so" (starting what runs), an answer like any other.
func (c *Client) do(ctx context.Context, method, path string, q url.Values) (*http.Response, error) {
	u := url.URL{Scheme: "http", Host: "docker", Path: path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return c.send(req)
}

func (c *Client) send(req *http.Request) (*http.Response, error) {
	ctx, method, path := req.Context(), req.Method, req.URL.Path
	res, err := c.hc.Do(req)
	if err != nil {
		return nil, dialError(ctx, err)
	}
	if res.StatusCode < 300 || res.StatusCode == http.StatusNotModified {
		return res, nil
	}
	defer res.Body.Close()
	var b struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&b)
	if b.Message == "" {
		b.Message = res.Status
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, b.Message)
	}
	if method != http.MethodGet {
		return nil, errors.New(b.Message) // the engine's own sentence, for the user
	}
	return nil, fmt.Errorf("docker %s: %s", path, b.Message)
}

func dialError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, fs.ErrPermission):
		return ErrDenied
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ECONNREFUSED):
		return ErrDown
	}
	return fmt.Errorf("%w: %v", ErrDown, err)
}
