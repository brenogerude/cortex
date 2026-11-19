// cmd/cortex-core - the orchestrator: API, web UI, node registry, host baseline.
// Built on the shared base (pkg/shared/base), like every Cortex binary.
package main

import "cortex/api/pkg/shared/base"

func main() { base.Main(base.Core) }
