// Package node is the shared model of a Cortex node: its role and the
// capabilities it serves. Each role is its own binary (pkg/shared/base):
//
//	cortex-core         role master: the UI and the node registry, no capability
//	cortex-containersd  role agent, capability containers
//	cortex-networkd     role agent, capability network
//	cortex-storaged     role agent, capability storage
//
// The master serves the host baseline and reaches every capability on a
// daemon, on its own host or another. Parse reads the role and capability
// words of a link request.
package node

import (
	"fmt"
	"sort"
	"strings"
)

// Role is what a node does in the cluster.
type Role string

const (
	Master Role = "master"
	Agent  Role = "agent"
)

// Capability is a domain of the server a node can manage.
type Capability string

const (
	// Containers: what runs in Docker.
	Containers Capability = "containers"
	// Network: gateway, DHCP/DNS, VPN policy, firewall (gateway.json).
	Network Capability = "network"
	// Storage: disks, pools, snapshots, scrub, SMB shares, backups,
	// kernel storage events.
	Storage Capability = "storage"
)

// All lists every capability, sorted.
var All = []Capability{Containers, Network, Storage}

// Spec is a node's role and its local capabilities.
type Spec struct {
	Role         Role
	Capabilities []Capability // sorted, no duplicates
}

// Parse reads the --role and --capabilities flags. An empty capability list
// means every capability on a master; an agent must name at least one.
func Parse(role, capabilities string) (Spec, error) {
	r := Role(strings.ToLower(strings.TrimSpace(role)))
	if r == "" {
		r = Master
	}
	if r != Master && r != Agent {
		return Spec{}, fmt.Errorf("unknown role %q (want master or agent)", role)
	}
	seen := map[Capability]bool{}
	for _, f := range strings.FieldsFunc(capabilities, func(c rune) bool { return c == ',' || c == '|' || c == ' ' }) {
		c := Capability(strings.ToLower(f))
		if !known(c) {
			return Spec{}, fmt.Errorf("unknown capability %q (want %s)", f, joined(All))
		}
		seen[c] = true
	}
	if len(seen) == 0 {
		if r == Agent {
			return Spec{}, fmt.Errorf("an agent needs --capabilities (%s)", joined(All))
		}
		for _, c := range All {
			seen[c] = true
		}
	}
	s := Spec{Role: r}
	for c := range seen {
		s.Capabilities = append(s.Capabilities, c)
	}
	sort.Slice(s.Capabilities, func(i, j int) bool { return s.Capabilities[i] < s.Capabilities[j] })
	return s, nil
}

// Has reports whether the node runs c locally.
func (s Spec) Has(c Capability) bool {
	for _, x := range s.Capabilities {
		if x == c {
			return true
		}
	}
	return false
}

func (s Spec) String() string {
	return fmt.Sprintf("%s (%s)", s.Role, joined(s.Capabilities))
}

func known(c Capability) bool {
	for _, x := range All {
		if x == c {
			return true
		}
	}
	return false
}

func joined(cs []Capability) string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return strings.Join(out, ", ")
}
