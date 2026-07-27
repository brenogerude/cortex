import { cn } from "@/lib/utils"

// CortexMark is the brand glyph: a rounded gradient tile holding an open ring
// (the "C") around a solid core. `live` uses the full brand gradient and pops
// in once; otherwise the tile is the dimmed tint, so a stopped system reads
// as quiet.
export function CortexMark({
  size = 26,
  live = false,
  className,
}: {
  size?: number
  live?: boolean
  className?: string
}) {
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center justify-center rounded-[28%] text-white",
        live
          ? "anim-pop bg-linear-140 from-brand-dim to-brand"
          : "bg-brand-dim",
        className,
      )}
      style={{ width: size, height: size }}
      aria-hidden="true"
    >
      <svg viewBox="0 0 24 24" width={size * 0.6} height={size * 0.6} fill="none">
        <path
          d="M17.5 6.8A7.5 7.5 0 1 0 17.5 17.2"
          stroke="currentColor"
          strokeWidth="2.6"
          strokeLinecap="round"
        />
        <circle cx="12" cy="12" r="2.6" fill="currentColor" />
      </svg>
    </span>
  )
}
