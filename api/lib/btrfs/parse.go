// api/lib/btrfs/parse.go - pure parsers over the btrfs and /proc/mounts text
// captured by List. No I/O, no command names; every function is total (bad
// input yields zero values, never a panic) so a partial frame degrades field by
// field.
package btrfs

import (
	"strconv"
	"strings"

	"cortex/api/internal/types"
)

// parseMounts reads /proc/self/mounts into a device -> mountpoint map for btrfs
// filesystems only. The first mount seen for a device wins (subvolume mounts of
// the same pool share the device).
func parseMounts(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[2] != "btrfs" {
			continue
		}
		dev, mount := f[0], f[1]
		if _, seen := out[dev]; !seen {
			out[dev] = mount
		}
	}
	return out
}

// shownFS is one filesystem as reported by `btrfs filesystem show`: its uuid and
// backing device paths.
type shownFS struct {
	uuid    string
	label   string
	devices []string
}

// parseShow reads `btrfs filesystem show --raw`. Each "Label:" line starts a new
// filesystem (uuid on the same line); "devid ... path X" lines list its devices.
func parseShow(text string) []shownFS {
	var out []shownFS
	var cur *shownFS
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		switch {
		case fields[0] == "Label:":
			out = append(out, shownFS{uuid: valueAfter(fields, "uuid:"), label: showLabel(line)})
			cur = &out[len(out)-1]
		case fields[0] == "devid" && cur != nil:
			if dev := valueAfter(fields, "path"); dev != "" {
				cur.devices = append(cur.devices, dev)
			}
		}
	}
	return out
}

// showLabel reads the label of a `Label: 'name'  uuid: ...` line; "none" means
// the pool has no label. Labels may hold spaces, so the quotes delimit it.
func showLabel(line string) string {
	i := strings.Index(line, "'")
	j := strings.LastIndex(line, "'")
	if i < 0 || j <= i {
		return ""
	}
	return line[i+1 : j]
}

// valueAfter returns the token following key in fields, or "" if absent.
func valueAfter(fields []string, key string) string {
	for i, f := range fields {
		if f == key && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return ""
}

// capacity is the parsed capacity + RAID profile of one pool.
type capacity struct {
	total int64
	used  int64
	free  int64
	raid  string
}

// parseUsage reads `btrfs filesystem usage -b` as usable capacity, not raw
// disk space. "Device size" and the overall "Used" count every copy and every
// parity stripe (3 x 6 TB RAID 5 reads 18 TB), so they are only a fallback.
// Used is the logical bytes of the Data, Metadata and System block groups;
// free is "Free (estimated)", which btrfs already divides by the data ratio;
// total is their sum (about 12 TB for that RAID 5). The RAID profile comes from
// the "Data,<profile>:" line.
func parseUsage(text string) capacity {
	var c capacity
	var rawUsed, logical int64
	groups := 0
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Device size:"):
			c.total = firstInt(trimmed)
		case strings.HasPrefix(trimmed, "Used:"):
			rawUsed = firstInt(trimmed)
		case strings.HasPrefix(trimmed, "Free (estimated):"):
			c.free = firstInt(trimmed)
		case strings.HasPrefix(trimmed, "Data,"), strings.HasPrefix(trimmed, "Metadata,"), strings.HasPrefix(trimmed, "System,"):
			// e.g. "Data,RAID5: Size:3062311682048, Used:3058950369280 (99.89%)".
			head, rest, _ := strings.Cut(trimmed, ":")
			if strings.HasPrefix(head, "Data,") {
				_, c.raid, _ = strings.Cut(head, ",")
			}
			if _, u, ok := strings.Cut(rest, "Used:"); ok {
				logical += firstInt(strings.NewReplacer(",", " ", "(", " ").Replace(u))
				groups++
			}
		}
	}
	c.used = rawUsed
	if groups > 0 && c.free > 0 {
		c.used = logical
		c.total = logical + c.free
	}
	return c
}

// parseStats reads `btrfs device stats`, summing each error class across all
// devices in the pool. Lines look like "[/dev/sda].corruption_errs   0".
func parseStats(text string) types.DeviceErrors {
	var e types.DeviceErrors
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.Atoi(f[len(f)-1])
		if err != nil {
			continue
		}
		key := f[0]
		switch {
		case strings.HasSuffix(key, ".read_io_errs"):
			e.Read += n
		case strings.HasSuffix(key, ".write_io_errs"):
			e.Write += n
		case strings.HasSuffix(key, ".flush_io_errs"):
			e.Flush += n
		case strings.HasSuffix(key, ".corruption_errs"):
			e.Corruption += n
		case strings.HasSuffix(key, ".generation_errs"):
			e.Generation += n
		}
	}
	return e
}

// firstInt returns the first whole number found in s, or 0 if none.
func firstInt(s string) int64 {
	for _, tok := range strings.Fields(s) {
		if n, err := strconv.ParseInt(tok, 10, 64); err == nil {
			return n
		}
	}
	return 0
}
