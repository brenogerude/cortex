// cmd/cortex-containersd - the containers daemon: what runs in Docker.
// Built on the shared base (pkg/shared/base), like every Cortex binary.
package main

import "cortex/api/pkg/shared/base"

func main() { base.Main(base.Containersd) }
