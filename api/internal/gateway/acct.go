// internal/gateway/acct.go - per-device LAN traffic. Cortex owns one
// nftables table (inet cortex_acct) whose forward chain only counts: two
// dynamic sets keep a byte counter per LAN client address, one for what the
// client sends (ip saddr in the LAN subnet) and one for what it receives (ip
// daddr in the LAN subnet). The chain runs after the filter chains (priority
// filter + 10) with policy accept, so it never changes a verdict and sees
// only traffic that was let through.
//
// The table is put back on every pass of EnsureForward (it does not survive
// a reboot) and replaced in one transaction when the LAN subnet changes;
// with no LAN it is removed and nothing is written. The page turns two
// readings into bytes per second and drops the counters of addresses that
// are no longer clients, so the sets stay as small as the LAN.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"sort"
	"strings"
	"time"

	"cortex/api/internal/types"
)

const (
	acctTable = "cortex_acct"
	acctUp    = "up"   // counters keyed by the sending client
	acctDown  = "down" // counters keyed by the receiving client
	acctSize  = 4096   // set capacity; past it new addresses are not counted
	// acctMinGap is the shortest interval a rate is computed over; a page
	// load sooner than that reuses the last rates.
	acctMinGap = time.Second
)

// acctReading is one client's byte counters.
type acctReading struct {
	up, down     uint64
	inUp, inDown bool // present in each set (only those are deleted)
}

// acctRate is a client's rate in bytes per second.
type acctRate struct{ up, down int64 }

// acctSubnet is the IPv4 subnet the accounting table counts ("" = no LAN).
func (c stored) acctSubnet() string {
	if c.Lan == nil {
		return ""
	}
	pfx, err := netip.ParsePrefix(c.Lan.Address)
	if err != nil || !pfx.Addr().Is4() {
		return ""
	}
	return pfx.Masked().String()
}

// acctRules are the chain's two counting rules for subnet, as nft lists them.
func acctRules(subnet string) []string {
	return []string{
		fmt.Sprintf("ip saddr %s add @%s { ip saddr counter }", subnet, acctUp),
		fmt.Sprintf("ip daddr %s add @%s { ip daddr counter }", subnet, acctDown),
	}
}

const acctHook = "type filter hook forward priority filter + 10; policy accept;"

// acctScript replaces the table in one nft transaction (creating it first
// so the delete never fails).
func acctScript(subnet string) string {
	set := func(name string) string {
		return fmt.Sprintf("set %s { type ipv4_addr; size %d; flags dynamic; }; ", name, acctSize)
	}
	r := acctRules(subnet)
	return fmt.Sprintf("table inet %[1]s {}; delete table inet %[1]s; table inet %[1]s { %[2]s%[3]schain forward { %[4]s %[5]s; %[6]s; }; }",
		acctTable, set(acctUp), set(acctDown), acctHook, r[0], r[1])
}

// acctCurrent says whether a `nft list table` listing already holds the
// chain for subnet.
func acctCurrent(listing, subnet string) bool {
	for _, want := range append(acctRules(subnet), acctHook) {
		if !strings.Contains(listing, want) {
			return false
		}
	}
	return true
}

// ensureAcctLocked puts the accounting table in place for the LAN, or removes
// it when there is no LAN. A host without nft is left alone.
func (s *Service) ensureAcctLocked(ctx context.Context) error {
	subnet := s.cfg.acctSubnet()
	listing, err := s.d.Run(ctx, []string{"nft", "list", "table", "inet", acctTable})
	present := err == nil
	if err != nil && !strings.Contains(listing, "No such file or directory") {
		return nil // nft is not installed or not usable
	}
	switch {
	case subnet == "" && present:
		if out, err := s.d.Run(ctx, []string{"nft", "delete", "table", "inet", acctTable}); err != nil {
			return fmt.Errorf("nft delete table %s: %s", acctTable, firstLine(out, err))
		}
	case subnet != "" && !(present && acctCurrent(listing, subnet)):
		if out, err := s.d.Run(ctx, []string{"nft", acctScript(subnet)}); err != nil {
			return fmt.Errorf("nft table %s: %s", acctTable, firstLine(out, err))
		}
	}
	return nil
}

// parseAcct reads the per-address counters out of `nft -j list table`.
func parseAcct(out string) (map[string]acctReading, error) {
	var doc struct {
		Nftables []struct {
			Set *struct {
				Name string `json:"name"`
				Elem []struct {
					Elem struct {
						Val     string `json:"val"`
						Counter struct {
							Bytes uint64 `json:"bytes"`
						} `json:"counter"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, err
	}
	got := map[string]acctReading{}
	for _, o := range doc.Nftables {
		if o.Set == nil || (o.Set.Name != acctUp && o.Set.Name != acctDown) {
			continue
		}
		for _, e := range o.Set.Elem {
			ip := e.Elem.Val
			if _, err := netip.ParseAddr(ip); err != nil {
				continue
			}
			r := got[ip]
			if o.Set.Name == acctUp {
				r.up, r.inUp = e.Elem.Counter.Bytes, true
			} else {
				r.down, r.inDown = e.Elem.Counter.Bytes, true
			}
			got[ip] = r
		}
	}
	return got, nil
}

// perSecond is the rate between two counter readings dt apart; 0 when the
// counter went back (the table was replaced) or no time passed.
func perSecond(cur, prev uint64, dt time.Duration) int64 {
	if cur < prev || dt <= 0 {
		return 0
	}
	return int64(float64(cur-prev) / dt.Seconds())
}

// acctRates turns two readings dt apart into rates. An address missing from
// the previous reading gets none (its first reading).
func acctRates(cur, prev map[string]acctReading, dt time.Duration) map[string]acctRate {
	rates := map[string]acctRate{}
	for ip, c := range cur {
		p, ok := prev[ip]
		if !ok {
			continue
		}
		rates[ip] = acctRate{up: perSecond(c.up, p.up, dt), down: perSecond(c.down, p.down, dt)}
	}
	return rates
}

// acctPrune is the nft command that drops the counters of addresses that are
// not in keep; nil when there is nothing to drop.
func acctPrune(cur map[string]acctReading, keep map[string]bool) []string {
	var up, down []string
	for ip, r := range cur {
		if keep[ip] {
			continue
		}
		if r.inUp {
			up = append(up, ip)
		}
		if r.inDown {
			down = append(down, ip)
		}
	}
	var cmds []string
	for _, set := range []struct {
		name string
		ips  []string
	}{{acctUp, up}, {acctDown, down}} {
		if len(set.ips) == 0 {
			continue
		}
		sort.Strings(set.ips)
		cmds = append(cmds, fmt.Sprintf("delete element inet %s %s { %s }", acctTable, set.name, strings.Join(set.ips, ", ")))
	}
	if len(cmds) == 0 {
		return nil
	}
	return []string{"nft", strings.Join(cmds, "; ")}
}

// clientTraffic fills each client's UpBps and DownBps from the accounting
// counters and drops the counters of addresses that are no longer clients.
// The previous reading and its time live in the Service (guarded by mu).
func (s *Service) clientTraffic(ctx context.Context, clients []types.GatewayClient) {
	out, err := s.d.Run(ctx, []string{"nft", "-j", "list", "table", "inet", acctTable})
	if err != nil {
		s.acctPrev, s.acctRates = nil, nil
		return
	}
	cur, err := parseAcct(out)
	if err != nil {
		return
	}
	// A device waiting to move to a fixed address still sends from the one
	// it holds (CurrentIP): that is where its traffic is counted.
	held := func(c types.GatewayClient) string {
		if c.CurrentIP != "" {
			return c.CurrentIP
		}
		return c.IP
	}
	keep := map[string]bool{}
	for _, c := range clients {
		keep[c.IP], keep[held(c)] = true, true
	}
	if argv := acctPrune(cur, keep); argv != nil {
		if out, err := s.d.Run(ctx, argv); err == nil {
			for ip := range cur {
				if !keep[ip] {
					delete(cur, ip)
				}
			}
		} else {
			log.Printf("gateway: traffic counters: %s", firstLine(out, err))
		}
	}
	now := s.d.Now()
	if dt := now.Sub(s.acctAt); s.acctPrev == nil || dt >= acctMinGap {
		rates := map[string]acctRate{}
		if s.acctPrev != nil {
			rates = acctRates(cur, s.acctPrev, dt)
		}
		s.acctPrev, s.acctAt, s.acctRates = cur, now, rates
	}
	for i := range clients {
		r := s.acctRates[held(clients[i])]
		clients[i].UpBps, clients[i].DownBps = r.up, r.down
	}
}
