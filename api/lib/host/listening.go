package host

import (
	"encoding/hex"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Listener is a port something on this machine listens on.
type Listener struct {
	Proto string // tcp, udp
	Addr  netip.Addr
	Port  int
}

// Listening reads every listening TCP and bound UDP socket.
func Listening() []Listener {
	var out []Listener
	for _, f := range []struct{ proto, file, state string }{
		{"tcp", "tcp", "0A"}, {"tcp", "tcp6", "0A"}, {"udp", "udp", "07"}, {"udp", "udp6", "07"},
	} {
		b, err := os.ReadFile("/proc/net/" + f.file)
		if err != nil {
			continue
		}
		out = append(out, parseListening(string(b), f.proto, f.state)...)
	}
	return out
}

// parseListening reads the sockets of /proc/net/{tcp,udp}* in one state.
func parseListening(text, proto, state string) []Listener {
	var out []Listener
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || f[3] != state {
			continue
		}
		a, p, _ := strings.Cut(f[1], ":")
		port, err := strconv.ParseInt(p, 16, 32)
		raw, herr := hex.DecodeString(a)
		if err != nil || herr != nil {
			continue
		}
		// Each 32-bit word is in the machine's own (little) order.
		for w := range slices.Chunk(raw, 4) {
			slices.Reverse(w)
		}
		if addr, ok := netip.AddrFromSlice(raw); ok {
			out = append(out, Listener{proto, addr.Unmap(), int(port)})
		}
	}
	return out
}
