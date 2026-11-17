import { useEffect, useState } from "react"

import { getNodeState } from "@/lib/api"
import type { State } from "@/lib/types"

const POLL_MS = 5000

// useNodeState polls an agent node's cards (its /api/state through the
// master): the master's live stream carries only its own. null name: off.
export function useNodeState(name: string | null): State | null {
  const [state, setState] = useState<State | null>(null)
  useEffect(() => {
    setState(null)
    if (!name) return
    let alive = true
    const load = () =>
      getNodeState(name)
        .then((s) => alive && setState(s))
        .catch(() => alive && setState({ cards: {} }))
    load()
    const t = setInterval(load, POLL_MS)
    return () => {
      alive = false
      clearInterval(t)
    }
  }, [name])
  return state
}
