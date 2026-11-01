// lib/netcfg/firewall.go - the gateway's own firewall as iptables specs.
//
// Rules live in their own chain, FwChain, jumped to from the top of the
// forward chain (DOCKER-USER with Docker, FORWARD without). The chain starts
// with a stateful return (replies to allowed connections pass), then one spec
// per source x destination of each rule, in order: the first match wins.
// "block" drops, "allow" returns to the forward chain (whose own rules, the
// LAN's accept, then apply). Every spec carries FwTag plus the rule id in its
// comment, so the counters of `iptables -v -S` map back to rules. Specs are
// written the way `iptables -S` prints them, so a listing compares as text.
package netcfg

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

const (
	// FwChain is Cortex's firewall chain.
	FwChain = "CORTEX-FW"
	// FwTag starts every comment of a firewall spec ("cortex-fw:<rule id>").
	FwTag = "cortex-fw"
)

// FwRule is one compiled rule: nil Src/Dst is any address.
type FwRule struct {
	ID    string
	Block bool
	Src   []netip.Prefix
	Dst   []netip.Prefix
	Proto string // "", tcp, udp, icmp
	Ports string // tcp/udp only: "80,443,8000:8100"
}

// FwJump is the forward chain's jump into FwChain.
func FwJump() []string {
	return []string{"-m", "comment", "--comment", FwTag, "-j", FwChain}
}

// FwEstablished lets replies through before any rule.
func FwEstablished() []string {
	return []string{"-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-m", "comment", "--comment", FwTag + ":established", "-j", "RETURN"}
}

// FirewallSpecs is the whole chain for rules (empty: no chain at all).
func FirewallSpecs(rules []FwRule) [][]string {
	if len(rules) == 0 {
		return nil
	}
	out := [][]string{FwEstablished()}
	for _, r := range rules {
		srcs, dsts := r.Src, r.Dst
		if len(srcs) == 0 {
			srcs = []netip.Prefix{{}}
		}
		if len(dsts) == 0 {
			dsts = []netip.Prefix{{}}
		}
		for _, s := range srcs {
			for _, d := range dsts {
				var spec []string
				if s.IsValid() {
					spec = append(spec, "-s", s.Masked().String())
				}
				if d.IsValid() {
					spec = append(spec, "-d", d.Masked().String())
				}
				if r.Proto != "" {
					spec = append(spec, "-p", r.Proto)
					if r.Ports != "" {
						spec = append(spec, "-m", "multiport", "--dports", r.Ports)
					}
				}
				target := "RETURN"
				if r.Block {
					target = "DROP"
				}
				spec = append(spec, "-m", "comment", "--comment", FwTag+":"+r.ID, "-j", target)
				out = append(out, spec)
			}
		}
	}
	return out
}

// FwListing reads `iptables [-v] -S chain`: the specs in order, and the
// packets each rule id matched (from -v's "-c packets bytes").
func FwListing(listing, chain string) (specs [][]string, hits map[string]int64) {
	hits = map[string]int64{}
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != "-A" || f[1] != chain {
			continue
		}
		spec := unquote(f[2:])
		var pkts int64
		for i := 0; i+2 < len(spec); i++ {
			if spec[i] == "-c" {
				pkts, _ = strconv.ParseInt(spec[i+1], 10, 64)
				spec = append(append([]string{}, spec[:i]...), spec[i+3:]...)
				break
			}
		}
		if id := FwRuleID(spec); id != "" {
			hits[id] += pkts
		}
		specs = append(specs, spec)
	}
	return specs, hits
}

// FwRuleID is the rule id in a spec's comment ("" when not a rule's).
func FwRuleID(spec []string) string {
	for i := 0; i+1 < len(spec); i++ {
		if spec[i] == "--comment" && strings.HasPrefix(spec[i+1], FwTag+":") {
			return strings.TrimPrefix(spec[i+1], FwTag+":")
		}
	}
	return ""
}

// SameSpecs compares two chains as text, in order.
func SameSpecs(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.Join(a[i], " ") != strings.Join(b[i], " ") {
			return false
		}
	}
	return true
}

var portsRe = regexp.MustCompile(`^\d{1,5}(:\d{1,5})?(,\d{1,5}(:\d{1,5})?)*$`)

// CheckPorts validates a multiport list: at most 15 ports (a range counts
// two), each 1-65535, ranges low:high.
func CheckPorts(p string) error {
	if !portsRe.MatchString(p) {
		return fmt.Errorf("ports must look like 80,443 or 8000:8100")
	}
	n := 0
	for _, part := range strings.Split(p, ",") {
		lo, hi, rng := strings.Cut(part, ":")
		a, _ := strconv.Atoi(lo)
		b := a
		n++
		if rng {
			b, _ = strconv.Atoi(hi)
			n++
		}
		if a < 1 || b > 65535 || b < a {
			return fmt.Errorf("port %s is out of range", part)
		}
	}
	if n > 15 {
		return fmt.Errorf("at most 15 ports (a range counts two)")
	}
	return nil
}

// RouteProto tags the static routes Cortex adds (ip route ... proto 200), so
// they can be listed and removed without touching anyone else's.
const RouteProto = "200"

// StaticRoute is one route to keep.
type StaticRoute struct {
	Dst netip.Prefix
	Via netip.Addr
	Dev string
}

// RouteArgs is the `ip route replace` argv tail of r.
func RouteArgs(r StaticRoute) []string {
	a := []string{r.Dst.Masked().String(), "via", r.Via.String()}
	if r.Dev != "" {
		a = append(a, "dev", r.Dev)
	}
	return append(a, "proto", RouteProto)
}
