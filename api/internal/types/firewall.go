// internal/types/firewall.go - the gateway's firewall: named address groups
// (aliases), ordered allow/block rules between them, and static routes. Part
// of the network capability (the router).
package types

// FwAlias is a named group of IPv4 addresses and subnets.
type FwAlias struct {
	Name    string   `json:"name"`
	Members []string `json:"members"`
	Note    string   `json:"note,omitempty"`
}

// FwRule is one forward rule, first match wins. From and To are "any",
// "lan" (the LAN subnet), an alias name, or an IPv4 address or subnet.
// Proto is any, tcp, udp or icmp; Ports (tcp/udp) like "80,443" or
// "8000:8100".
type FwRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Action  string `json:"action"` // allow or block
	From    string `json:"from"`
	To      string `json:"to"`
	Proto   string `json:"proto"`
	Ports   string `json:"ports,omitempty"`
	// Hits is how many packets the rule matched since it was applied (read
	// only, from the kernel's counters).
	Hits int64 `json:"hits"`
}

// StaticRoute sends a subnet through a gateway on the LAN or WAN side.
type StaticRoute struct {
	Dst  string `json:"dst"`
	Via  string `json:"via"`
	Dev  string `json:"dev,omitempty"`
	Note string `json:"note,omitempty"`
	// Active: the kernel holds it now (read only).
	Active bool `json:"active"`
}

// FirewallConfig is what PUT /api/gateway/firewall replaces as a whole.
type FirewallConfig struct {
	Aliases []FwAlias     `json:"aliases"`
	Rules   []FwRule      `json:"rules"`
	Routes  []StaticRoute `json:"routes"`
}

// FirewallData is GET /api/gateway/firewall.
type FirewallData struct {
	FirewallConfig `tstype:",extends"`
	// Builtins are the aliases every rule may name: any, and lan when a LAN
	// is set up (its subnet).
	Builtins []FwAlias `json:"builtins"`
	// Applied: the rules are in the kernel (the chain exists and matches).
	Applied bool `json:"applied"`
	// Dropped is the packets blocked by every rule since they were applied.
	Dropped int64 `json:"dropped"`
	// Pending is the change waiting for Keep (the whole gateway's).
	Pending *PendingChange `json:"pending"`
}
