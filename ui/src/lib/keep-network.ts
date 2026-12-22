// keep-network.ts - keeps a network change without anyone pressing a button.
//
// The server undoes a change nobody confirms in time. The browser confirms it
// by itself, a moment after it was applied: a request that gets through the
// changed network proves the server is still within reach. When none does, the
// server puts the old settings back.
import type { PendingChange } from "@/lib/types"

const SETTLE_MS = 3000 // the network takes this long to be the new one
const RETRY_MS = 2000
const REPLY_MS = 5000

// lost: no request gets through. kept, undone: how it ended. gone: another
// page dealt with it.
export type NetworkChange = { state: "lost" | "kept" | "undone" | "gone"; summary: string }

const listeners = new Set<(c: NetworkChange) => void>()
const working = new Set<string>()

// onNetworkChange hears how the change under way does; it returns the unsubscribe.
export function onNetworkChange(cb: (c: NetworkChange) => void): () => void {
  listeners.add(cb)
  return () => void listeners.delete(cb)
}

const wait = (ms: number) => new Promise((done) => setTimeout(done, ms))

// keepNetwork confirms a pending change of a node ("" is the one serving the page).
export async function keepNetwork(node: string, pending?: PendingChange | null) {
  if (!pending || working.has(node)) return
  working.add(node)
  const tell = (state: NetworkChange["state"]) => listeners.forEach((cb) => cb({ state, summary: pending.summary }))
  let lost = false
  try {
    await wait(SETTLE_MS)
    for (;;) {
      const status = await confirm(node)
      if (status >= 200 && status < 300) return tell("kept")
      if (status === 404) return tell(lost ? "undone" : "gone")
      if (status === 401) return tell("gone")
      if (!lost) tell("lost")
      lost = true
      await wait(RETRY_MS)
    }
  } finally {
    working.delete(node)
  }
}

// confirm returns the status, 0 when no answer came.
async function confirm(node: string): Promise<number> {
  try {
    const res = await fetch("/api/gateway/confirm", { method: "POST", headers: node ? { "X-Cortex-Node": node } : {}, signal: AbortSignal.timeout(REPLY_MS) })
    return res.status
  } catch {
    return 0
  }
}
