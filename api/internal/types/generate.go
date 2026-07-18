// internal/types/generate.go
package types

// These Go structs are the single source of truth for the frontend TS contract
// (ui/src/lib/types.ts). Regenerate with `make types` from api/.
//
//go:generate sh -c "cd ../.. && $(go env GOBIN)/tygo generate"
