import { useEffect, useState } from "react"

import { getContainersOf } from "@/lib/api"
import { resolveSection, sectionHosts } from "@/lib/node"
import type { NodeSummary } from "@/lib/types"

const POLL_MS = 60_000

// useAttention names the containers that need a look on every machine with
// the containers daemon, for the menu. Read once a minute, and not while the
// tab is hidden.
export function useAttention(nodes: NodeSummary[]): string[] {
  const [names, setNames] = useState<string[]>([])
  const targets = sectionHosts(nodes, "containers").flatMap((h) => resolveSection(h, "containers").target ?? []).join()
  useEffect(() => {
    let live = true
    const load = () => {
      if (document.hidden) return
      // A machine that does not answer has its own sign, on Nodes.
      void Promise.all(targets.split(",").filter(Boolean).map((t) => getContainersOf(t).then((d) => d.containers, () => [])))
        .then((all) => live && setNames(all.flat().filter((c) => c.attention).map((c) => c.name)))
    }
    load()
    const t = setInterval(load, POLL_MS)
    document.addEventListener("visibilitychange", load)
    return () => {
      live = false
      clearInterval(t)
      document.removeEventListener("visibilitychange", load)
    }
  }, [targets])
  return names
}
