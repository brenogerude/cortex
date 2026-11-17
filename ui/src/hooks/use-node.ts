import { useEffect, useState } from "react"

import { getNode } from "@/lib/api"
import type { NodeInfo } from "@/lib/types"

// useNode loads this node's role and capability bindings once. It stays null
// on error (an older server without /api/node): every section then counts as
// local, which is what that server is.
export function useNode(): NodeInfo | null {
  const [node, setNode] = useState<NodeInfo | null>(null)
  useEffect(() => {
    let alive = true
    getNode()
      .then((n) => alive && setNode(n))
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [])
  return node
}
