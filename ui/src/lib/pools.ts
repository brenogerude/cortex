import type { Filesystem } from "./types"

// poolName is what the UI calls a pool and what a user types to confirm an
// action on it; it matches pools.Name on the server.
export function poolName(fs: Filesystem): string {
  return fs.label || fs.uuid.slice(0, 8)
}
