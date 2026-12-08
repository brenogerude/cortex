import { useCallback, useEffect, useState } from "react"

import { getNodes } from "@/lib/api"
import type { NodeSummary } from "@/lib/types"

// POLL_MS matches the master's agent poll: a fresher read shows nothing new.
export const POLL_MS = 5000

// useNodes polls the cluster's nodes (the master's own first). It stays
// empty on an instance without /api/nodes (a node's own UI, an older
// master): there is then nothing to pick between. loaded turns true once
// the first poll has answered, either way.
export function useNodes(): { nodes: NodeSummary[]; loaded: boolean; reload: () => void } {
  const [nodes, setNodes] = useState<NodeSummary[]>([])
  const [loaded, setLoaded] = useState(false)
  const load = useCallback(() => {
    getNodes()
      .then((d) => setNodes(d.nodes))
      .catch(() => {})
      .finally(() => setLoaded(true))
  }, [])
  useEffect(() => {
    load()
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [load])
  return { nodes, loaded, reload: load }
}
