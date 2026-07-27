import { Icon, type IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

export type TileHue = "pink" | "purple" | "green" | "blue" | "orange" | "ink"

const SIZE = {
  sm: { box: "size-4 rounded-sm", icon: 10 },
  md: { box: "size-[22px] rounded-md", icon: 13 },
  lg: { box: "size-10 rounded-xl", icon: 20 },
} as const

// GlyphTile is the small gradient tile that carries an icon in white: the
// identity mark of a section, an app or a page. The hue is a light-to-deep
// pair from the tile tokens, so every tile in the UI comes from one palette.
export function GlyphTile({
  icon,
  hue,
  size = "md",
  className,
}: {
  icon: IconGlyph
  hue: TileHue
  size?: keyof typeof SIZE
  className?: string
}) {
  const s = SIZE[size]
  return (
    <span
      className={cn("inline-grid shrink-0 place-items-center text-white", s.box, className)}
      style={{ background: `linear-gradient(140deg, var(--tile-${hue}-a), var(--tile-${hue}-b))` }}
      aria-hidden="true"
    >
      <Icon icon={icon} size={s.icon} />
    </span>
  )
}
