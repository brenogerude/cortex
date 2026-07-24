// lib/config/config.go
package config

import (
	"bufio"
	"os"
	"strings"
	"time"
)

const (
	defaultInterval  = 15 * time.Second
	defaultDir       = "/srv/cortex/data"
	defaultRetention = 24 * time.Hour
)

// Config is the parsed setup.toml. Zero third-party deps: it understands a flat
// subset (sections, key = value, quoted strings, Go duration strings).
type Config struct {
	intervals map[string]time.Duration
	dir       string
	retention time.Duration
	// master is [node] master: whether this instance is the cluster's master
	// (web UI, Topology, Nodes). nil when the file does not say.
	master *bool
}

// Defaults is the built-in config used when setup.toml is absent or partial.
func Defaults() Config {
	return Config{
		intervals: map[string]time.Duration{"default": defaultInterval},
		dir:       defaultDir,
		retention: defaultRetention,
	}
}

// Load parses the setup.toml at path. A missing file is not an error: it returns
// Defaults(). Unparseable values fall back to the default for that key.
func Load(path string) (Config, error) {
	c := Defaults()
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return c, err
	}
	defer f.Close()

	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		switch section {
		case "intervals":
			if d, err := time.ParseDuration(val); err == nil {
				c.intervals[key] = d
			}
		case "node":
			if key == "master" {
				switch strings.ToLower(val) {
				case "true":
					v := true
					c.master = &v
				case "false":
					v := false
					c.master = &v
				}
			}
		case "storage":
			switch key {
			case "dir":
				if val != "" {
					c.dir = val
				}
			case "retention":
				if d, err := time.ParseDuration(val); err == nil {
					c.retention = d
				}
			}
		}
	}
	return c, sc.Err()
}

// IntervalOr returns the dataset's own interval when setup.toml names it,
// else fallback. Unlike Interval it skips the "default" key, so heavy
// collectors keep their slower pace when only the default is set.
func (c Config) IntervalOr(dataset string, fallback time.Duration) time.Duration {
	if d, ok := c.intervals[dataset]; ok {
		return d
	}
	return fallback
}

// Interval returns the poll interval for a dataset, falling back to the
// "default" key and then the built-in default.
func (c Config) Interval(dataset string) time.Duration {
	if d, ok := c.intervals[dataset]; ok {
		return d
	}
	if d, ok := c.intervals["default"]; ok {
		return d
	}
	return defaultInterval
}

func (c Config) StorageDir() string       { return c.dir }
func (c Config) Retention() time.Duration { return c.retention }

// Master is [node] master: true when this instance is the cluster's master
// (it runs the cluster: Topology, joining and updating nodes), false on a
// node, which serves its own web UI and exports its capabilities to a master. When the file does not say,
// fallback decides (cortex-core is the master unless told otherwise).
func (c Config) Master(fallback bool) bool {
	if c.master == nil {
		return fallback
	}
	return *c.master
}
