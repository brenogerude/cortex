import { useCallback, useEffect, useState } from "react"

import { getMoves } from "@/lib/api"
import { isActive } from "@/lib/moves"
import type { Moves } from "@/lib/types"

// A move that runs is read often enough to watch it; otherwise the list only
// has to notice one that began elsewhere.
const BUSY_MS = 2000
const IDLE_MS = 15_000

// useMoves reads the moves between machines. null until the first answer,
// and where nothing can move: a node's own page.
export function useMoves(): { moves: Moves | null; reload: () => Promise<void> } {
  const [moves, setMoves] = useState<Moves | null>(null)
  const reload = useCallback(async () => {
    try {
      setMoves(await getMoves())
    } catch {
      // The last answer stays; the next read is soon.
    }
  }, [])
  const busy = moves?.moves.some(isActive) ?? false
  useEffect(() => {
    void reload()
    const t = setInterval(() => !document.hidden && void reload(), busy ? BUSY_MS : IDLE_MS)
    return () => clearInterval(t)
  }, [reload, busy])
  return { moves, reload }
}
