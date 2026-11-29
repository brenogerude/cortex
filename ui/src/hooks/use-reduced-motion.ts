import { useEffect, useState } from "react"

// useReducedMotion: the viewer asked the system for less animation.
export function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(false)
  useEffect(() => {
    const m = typeof window !== "undefined" && window.matchMedia ? window.matchMedia("(prefers-reduced-motion: reduce)") : null
    if (!m) return
    setReduced(m.matches)
    const on = () => setReduced(m.matches)
    m.addEventListener?.("change", on)
    return () => m.removeEventListener?.("change", on)
  }, [])
  return reduced
}
