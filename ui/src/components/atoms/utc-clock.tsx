import { useEffect, useState } from "react"

function utcNow(): string {
  const d = new Date()
  const p = (n: number) => String(n).padStart(2, "0")
  return `${p(d.getUTCHours())}:${p(d.getUTCMinutes())}:${p(d.getUTCSeconds())}`
}

// UtcClock is the header's live mono readout. Ticks every second; interval is
// cleaned up on unmount.
export function UtcClock() {
  const [time, setTime] = useState(utcNow)

  useEffect(() => {
    const id = setInterval(() => setTime(utcNow()), 1000)
    return () => clearInterval(id)
  }, [])

  return (
    <span className="hidden text-xs text-muted-foreground num sm:inline">
      <b className="font-medium text-foreground">{time}</b> UTC
    </span>
  )
}
