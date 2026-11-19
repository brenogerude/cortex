// cmd/cortex-networkd - the network daemon: router, firewall, static routes, VPN policy.
// Built on the shared base (pkg/shared/base), like every Cortex binary.
package main

import "cortex/api/pkg/shared/base"

func main() { base.Main(base.Networkd) }
