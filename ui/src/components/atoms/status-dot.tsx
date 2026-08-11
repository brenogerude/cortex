import { cn } from "@/lib/utils"

export type Tone = "ok" | "warn" | "bad" | "idle" | "live"

// Halo: a 3px ring of the same hue at low alpha, so the dot reads as a lit LED.
const HALO: Record<Tone, string> = {
  ok: "ring-3 ring-success/15",
  warn: "ring-3 ring-warning/15",
  bad: "ring-3 ring-danger/15",
  idle: "",
  live: "ring-3 ring-brand/15",
}

const TONE: Record<Tone, string> = {
  ok: "bg-success",
  warn: "bg-warning",
  bad: "bg-danger",
  idle: "bg-muted-foreground/40",
  live: "bg-brand",
}

// StatusDot is a small colored indicator. `pulse` adds a soft ping halo for
// active states (e.g. a running scrub). The `live` tone is the brand identity
// signal, kept distinct from the `ok` health status.
export function StatusDot({
  tone,
  pulse = false,
  halo = true,
  className,
}: {
  tone: Tone
  pulse?: boolean
  // halo: false drops the lit ring, for dots that sit next to each other in
  // badges and must read the same size whatever their tone.
  halo?: boolean
  className?: string
}) {
  return (
    <span className={cn("relative inline-flex size-2.5", className)}>
      {pulse && (
        <span
          className={cn(
            "absolute inline-flex size-full animate-ping rounded-full opacity-60",
            TONE[tone],
          )}
        />
      )}
      <span
        className={cn(
          "relative inline-flex size-full rounded-full",
          TONE[tone],
          halo && HALO[tone],
        )}
      />
    </span>
  )
}
