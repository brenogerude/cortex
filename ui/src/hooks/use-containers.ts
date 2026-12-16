import { useCallback, useEffect, useState } from "react"

import { getContainers, openContainersStream } from "@/lib/api"
import { USAGE_KEPT } from "@/lib/containers"
import type { ContainersData, ContainerUsage } from "@/lib/types"

// RETRY_MS is the pause before a stream the server refused is opened again
// (EventSource reconnects by itself only after a broken connection).
const RETRY_MS = 5000

// useContainers reads the Containers page and follows its changes on one
// stream while the page is open. error is the last failed read; what was
// read before it stays. usage is the last two minutes of what they use: it
// starts empty and is kept nowhere else.
export function useContainers() {
  const [data, setData] = useState<ContainersData | null>(null)
  const [usage, setUsage] = useState<ContainerUsage[]>([])
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getContainers())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined
    let close = () => {}
    const connect = () => {
      close = openContainersStream({
        onData: (d) => {
          setData(d)
          setError("")
        },
        onUsage: (u) => setUsage((was) => [...was.slice(1 - USAGE_KEPT), u]),
        // A stream has no error text: the plain read says what is wrong.
        onError: (refused) => {
          void load()
          if (refused) {
            close()
            timer = setTimeout(connect, RETRY_MS)
          }
        },
      })
    }
    void load()
    connect()
    return () => {
      clearTimeout(timer)
      close()
    }
  }, [load])

  return { data, usage, error, loading, load }
}
