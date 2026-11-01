// lib/netcfg/ifupdown.go - handing a port between ifupdown and networkd.
//
// Debian runs its network with ifupdown: /etc/network/interfaces (and the
// files it sources from interfaces.d) holds an `iface <port>` stanza and an
// `auto` or `allow-hotplug` line per port. When Cortex takes a port, both
// would run a DHCP client on it, so the port's lines are commented out with
// a per-port marker; giving the port back removes exactly those markers.
// Lines that name several ports lose only this port, through a generated
// line that the marker before it identifies.
package netcfg

import (
	"strings"
)

func offMark(port string) string   { return "#cortex-networkd " + port + ": " }
func addedMark(port string) string { return "#cortex-networkd " + port + " added:" }

// stanzaStart reports whether a line's first word opens a new stanza, which
// ends the option lines of the iface stanza before it.
func stanzaStart(word string) bool {
	switch word {
	case "iface", "mapping", "auto", "source", "source-directory", "rename":
		return true
	}
	return strings.HasPrefix(word, "allow-")
}

// IfupdownRelease comments out every line of text that makes ifupdown manage
// port: its iface stanzas with their options, and port's name on auto and
// allow-* lines. changed is false when ifupdown does not manage port here.
func IfupdownRelease(text, port string) (out string, changed bool) {
	lines := strings.Split(text, "\n")
	res := make([]string, 0, len(lines)+2)
	inIface := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			res = append(res, l)
			continue
		}
		f := strings.Fields(t)
		if !stanzaStart(f[0]) {
			if inIface {
				res, changed = append(res, offMark(port)+l), true
			} else {
				res = append(res, l)
			}
			continue
		}
		inIface = false
		switch {
		case f[0] == "iface" && len(f) > 1 && f[1] == port:
			inIface = true
			res, changed = append(res, offMark(port)+l), true
		case (f[0] == "auto" || strings.HasPrefix(f[0], "allow-")) && contains(f[1:], port):
			res, changed = append(res, offMark(port)+l), true
			if rest := without(f[1:], port); len(rest) > 0 {
				res = append(res, addedMark(port), f[0]+" "+strings.Join(rest, " "))
			}
		default:
			res = append(res, l)
		}
	}
	return strings.Join(res, "\n"), changed
}

// IfupdownReturn undoes IfupdownRelease for port, leaving every other line,
// other ports' markers included, as it is.
func IfupdownReturn(text, port string) (out string, changed bool) {
	lines := strings.Split(text, "\n")
	res := make([]string, 0, len(lines))
	skip := false
	for _, l := range lines {
		switch {
		case skip:
			skip = false
		case l == addedMark(port):
			skip, changed = true, true
		case strings.HasPrefix(l, offMark(port)):
			res, changed = append(res, strings.TrimPrefix(l, offMark(port))), true
		default:
			res = append(res, l)
		}
	}
	return strings.Join(res, "\n"), changed
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func without(xs []string, x string) []string {
	var out []string
	for _, v := range xs {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

// RenderResolv is /etc/resolv.conf for a host where nothing else writes it
// once Cortex owns the uplink (ifupdown's DHCP client wrote it before).
func RenderResolv(dns []string) string {
	var b strings.Builder
	b.WriteString(Marker + "\n")
	for _, d := range dns {
		b.WriteString("nameserver " + d + "\n")
	}
	return b.String()
}
