import { useEffect, useRef, useState } from "react"
import type { ReactNode } from "react"

import {
  TelemetryContext,
  pushHistories,
  seedHistories,
} from "@/hooks/telemetry-context"
import type { Histories } from "@/hooks/telemetry-context"
import type { ResourceSnapshot } from "@/lib/types"

// TelemetryProvider no longer opens its own SSE connection: the app's single
// EventSource lives in useCortex, which passes the latest ResourceSnapshot
// down as a prop. This effect only maintains the short per-metric histories.
// Snapshot is null until the first frame arrives; consumers guard for that.
// The first frame seeds histories, later ones push.
export function TelemetryProvider({
  snapshot,
  children,
}: {
  snapshot: ResourceSnapshot | null
  children: ReactNode
}) {
  const [histories, setHistories] = useState<Histories | null>(null)
  const seeded = useRef(false)

  useEffect(() => {
    if (!snapshot) return
    setHistories((h) => {
      if (!seeded.current || h === null) {
        seeded.current = true
        return seedHistories(snapshot)
      }
      return pushHistories(h, snapshot)
    })
  }, [snapshot])

  return (
    <TelemetryContext.Provider value={{ snapshot, histories }}>
      {children}
    </TelemetryContext.Provider>
  )
}
