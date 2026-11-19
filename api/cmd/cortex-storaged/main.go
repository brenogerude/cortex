// cmd/cortex-storaged - the storage daemon: pools, bays, snapshots, shares, backups.
// Built on the shared base (pkg/shared/base), like every Cortex binary.
package main

import "cortex/api/pkg/shared/base"

func main() { base.Main(base.Storaged) }
