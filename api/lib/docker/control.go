// lib/docker/control.go - what changes a container, and what is read from a
// running one: its output and what it uses.
package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Act runs one lifecycle verb on a container: start, stop, restart or kill.
// Stop and restart wait for the container's own grace period.
func (c *Client) Act(ctx context.Context, id, verb string) error {
	res, err := c.open(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/"+verb, nil)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// SetRestart changes what the engine does when a container ends: no, always,
// unless-stopped or on-failure, with the most tries of the last (0: no end).
func (c *Client) SetRestart(ctx context.Context, id, policy string, tries int) error {
	return c.tell(ctx, "/containers/"+url.PathEscape(id)+"/update",
		map[string]any{"RestartPolicy": map[string]any{"Name": policy, "MaximumRetryCount": tries}}, nil)
}

// Remove deletes a stopped container. Its volumes stay.
func (c *Client) Remove(ctx context.Context, id string) error {
	res, err := c.open(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// Size is what a container wrote over its image, and the image with it. The
// engine walks the files for it: slow on a large container.
type Size struct {
	Written int64 `json:"SizeRw"`
	Total   int64 `json:"SizeRootFs"`
}

// Size measures one container.
func (c *Client) Size(ctx context.Context, id string) (Size, error) {
	var out Size
	err := c.versioned(ctx, "/containers/"+url.PathEscape(id)+"/json", url.Values{"size": {"1"}}, &out)
	return out, err
}

// Sample is one reading of a container's counters. All but Memory and PIDs
// only grow; what it uses now is the difference of two.
type Sample struct {
	At          time.Time
	CPU, System uint64 // nanoseconds: its own, and the machine's
	CPUs        int
	Memory      int64 // bytes, without the file cache it can give back
	MemoryLimit int64
	Rx, Tx      int64
	Read, Write int64
	PIDs        int
}

// Sample reads a running container's counters once.
func (c *Client) Sample(ctx context.Context, id string) (Sample, error) {
	var v struct {
		Read time.Time `json:"read"`
		CPU  struct {
			Usage struct {
				Total  uint64   `json:"total_usage"`
				PerCPU []uint64 `json:"percpu_usage"`
			} `json:"cpu_usage"`
			System uint64 `json:"system_cpu_usage"`
			Online int    `json:"online_cpus"`
		} `json:"cpu_stats"`
		Memory struct {
			Usage int64            `json:"usage"`
			Limit int64            `json:"limit"`
			Stats map[string]int64 `json:"stats"`
		} `json:"memory_stats"`
		Networks map[string]struct {
			Rx int64 `json:"rx_bytes"`
			Tx int64 `json:"tx_bytes"`
		} `json:"networks"`
		Blkio struct {
			Bytes []struct {
				Op    string `json:"op"`
				Value int64  `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
		PIDs struct {
			Current int `json:"current"`
		} `json:"pids_stats"`
	}
	// one-shot: without it the engine waits a second for a second reading.
	q := url.Values{"stream": {"false"}, "one-shot": {"true"}}
	if err := c.versioned(ctx, "/containers/"+url.PathEscape(id)+"/stats", q, &v); err != nil {
		return Sample{}, err
	}
	s := Sample{At: v.Read, CPU: v.CPU.Usage.Total, System: v.CPU.System, CPUs: v.CPU.Online,
		Memory: v.Memory.Usage, MemoryLimit: v.Memory.Limit, PIDs: v.PIDs.Current}
	if s.CPUs == 0 {
		s.CPUs = len(v.CPU.Usage.PerCPU)
	}
	// What `docker stats` takes off: cgroup v2, then v1.
	cache, ok := v.Memory.Stats["inactive_file"]
	if !ok {
		cache = v.Memory.Stats["total_inactive_file"]
	}
	if cache < s.Memory {
		s.Memory -= cache
	}
	for _, n := range v.Networks {
		s.Rx += n.Rx
		s.Tx += n.Tx
	}
	for _, b := range v.Blkio.Bytes {
		switch strings.ToLower(b.Op) {
		case "read":
			s.Read += b.Value
		case "write":
			s.Write += b.Value
		}
	}
	return s, nil
}

// Line is one line a container wrote. At is when, as the engine recorded it.
type Line struct {
	At   string
	Err  bool // written to standard error
	Text string
}

// LogOptions picks what of a container's output is read: its last Tail
// lines, or what it wrote after Since when that is set; then what follows.
type LogOptions struct {
	Tail  int
	Since string // the At of a line already read
	TTY   bool   // a container with a terminal writes one plain stream
}

// maxLine bounds one line of output.
const maxLine = 16 << 10

// Logs calls line for each line of a container's output until it stops or
// ctx ends.
func (c *Client) Logs(ctx context.Context, id string, o LogOptions, line func(Line)) error {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "follow": {"1"}, "tail": {strconv.Itoa(o.Tail)}}
	if o.Since != "" {
		at, err := time.Parse(time.RFC3339Nano, o.Since)
		if err != nil {
			return fmt.Errorf("since: %w", err)
		}
		at = at.Add(time.Nanosecond) // the engine includes the instant itself
		q.Set("since", fmt.Sprintf("%d.%09d", at.Unix(), at.Nanosecond()))
		q.Set("tail", "all")
	}
	res, err := c.open(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if o.TTY {
		err = splitLines(res.Body, func(s string) { line(logLine(s, false)) })
	} else {
		err = splitFrames(res.Body, line)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// logLine takes the engine's timestamp off a line.
func logLine(s string, isErr bool) Line {
	at, text, _ := strings.Cut(s, " ")
	return Line{At: at, Err: isErr, Text: strings.TrimRight(text, "\r")}
}

func splitLines(r io.Reader, f func(string)) error {
	br := bufio.NewReaderSize(r, maxLine)
	for {
		b, err := br.ReadSlice('\n')
		if len(b) > 0 {
			f(strings.TrimSuffix(string(b), "\n"))
		}
		for errors.Is(err, bufio.ErrBufferFull) { // drop the rest of a line that is too long
			_, err = br.ReadSlice('\n')
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// splitFrames reads the engine's multiplexed output: frames of one stream
// each, an 8 byte head (stream, length) before the bytes. A frame is a piece
// of a line at worst, so each stream keeps its unfinished one.
func splitFrames(r io.Reader, line func(Line)) error {
	var head [8]byte
	var rest [3]strings.Builder
	br := bufio.NewReader(r)
	for {
		if _, err := io.ReadFull(br, head[:]); err != nil {
			for i := range rest {
				if rest[i].Len() > 0 {
					line(logLine(rest[i].String(), i == 2))
				}
			}
			if err == io.EOF {
				return nil
			}
			return err
		}
		n := int(head[0])
		if n > 2 {
			return fmt.Errorf("docker logs: unknown stream %d", n)
		}
		left := int64(binary.BigEndian.Uint32(head[4:]))
		for left > 0 {
			b := make([]byte, min(left, maxLine))
			if _, err := io.ReadFull(br, b); err != nil {
				return err
			}
			left -= int64(len(b))
			for len(b) > 0 {
				part, after, ended := strings.Cut(string(b), "\n")
				if room := maxLine - rest[n].Len(); room > 0 {
					rest[n].WriteString(part[:min(len(part), room)])
				}
				if !ended {
					break
				}
				line(logLine(rest[n].String(), n == 2))
				rest[n].Reset()
				b = []byte(after)
			}
		}
	}
}
