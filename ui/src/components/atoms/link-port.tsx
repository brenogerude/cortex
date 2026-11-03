import { cn } from "@/lib/utils"

// PortKind is how a link's speed reads on the jack, the way the hardware
// shows it: an RJ45 whose two LEDs are green at gigabit and green plus amber
// at 2.5G and 5G (multi-gig), an SFP+ cage at 10G and up.
export type PortKind = "down" | "gigabit" | "multigig" | "sfp"

export function portKind(up: boolean, speedMbps: number): PortKind {
  if (!up) return "down"
  if (speedMbps >= 10_000) return "sfp"
  if (speedMbps > 1000) return "multigig"
  return "gigabit"
}

// LinkPort draws the jack for a link (front view, 16px): its LEDs lit and
// blinking while the link is up, dark when the cable is out.
export function LinkPort({ up, speedMbps, className }: { up: boolean; speedMbps: number; className?: string }) {
  const kind = portKind(up, speedMbps)
  const lit = kind !== "down"
  const led = (tone: string) => cn(lit ? cn(tone, "animate-pulse") : "fill-current opacity-30")
  if (kind === "sfp") {
    return (
      <svg viewBox="0 0 16 16" aria-hidden data-port={kind} className={cn("size-4 shrink-0", className)}>
        <rect x="0.75" y="3.75" width="14.5" height="8.5" rx="1.5" className="fill-none stroke-current" strokeWidth="1.2" />
        <rect x="3" y="6.5" width="10" height="3" rx="0.6" className="fill-current opacity-70" />
        <rect x="11.5" y="4.6" width="2.6" height="1.2" rx="0.4" className={led("fill-success")} />
      </svg>
    )
  }
  return (
    <svg viewBox="0 0 16 16" aria-hidden data-port={kind} className={cn("size-4 shrink-0", className)}>
      <rect x="0.75" y="2.75" width="14.5" height="11.5" rx="1.5" className="fill-none stroke-current" strokeWidth="1.2" />
      <path d="M4 6.5h8v4.5h-1.75v1.5h-4.5v-1.5H4Z" className="fill-current opacity-70" />
      <rect x="2.2" y="4" width="2.6" height="1.3" rx="0.4" className={led("fill-success")} />
      <rect x="11.2" y="4" width="2.6" height="1.3" rx="0.4" className={led(kind === "multigig" ? "fill-warning" : "fill-success")} />
    </svg>
  )
}
