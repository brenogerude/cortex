import { useEffect, useRef, useState } from "react"

import { onNetworkChange } from "@/lib/keep-network"
import { toast } from "@/lib/toast"

// useNetworkChange reloads the page once the change under way is settled, and
// says whether the server is out of reach meanwhile.
export function useNetworkChange(reload: () => void): boolean {
  const [lost, setLost] = useState(false)
  const again = useRef(reload)
  useEffect(() => {
    again.current = reload
  }, [reload])
  useEffect(() => onNetworkChange((c) => {
    setLost(c.state === "lost")
    if (c.state === "undone") toast.error("The network change was undone", `This page lost the server after it: ${c.summary}.`)
    if (c.state !== "lost") again.current()
  }), [])
  return lost
}
