import type { ReactNode } from "react"

import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import type { IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

// PageHeader opens a page: a large breathing glyph tile, the page title set
// large and tight, an optional muted line above it, and a row of status
// chips, all centred on the tile; aside sits after the title (the instance
// picker). Actions sit at the right edge, on the
// title row, and wrap under the title on phones.
export function PageHeader({
  icon,
  hue,
  title,
  aside,
  eyebrow,
  chips,
  actions,
  className,
}: {
  icon: IconGlyph
  hue: TileHue
  title: ReactNode
  aside?: ReactNode
  eyebrow?: ReactNode
  chips?: ReactNode
  actions?: ReactNode
  className?: string
}) {
  return (
    <div className={cn("flex flex-wrap items-center gap-x-4 gap-y-3", className)}>
      <GlyphTile icon={icon} hue={hue} size="lg" className="anim-morph" />
      <div className="min-w-0 flex-1">
        {eyebrow && <div className="text-xs font-medium text-muted-foreground">{eyebrow}</div>}
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          <h1 className="anim-word-in min-w-0 truncate text-2xl font-medium leading-tight tracking-[-0.02em] text-foreground sm:text-3xl">
            {title}
          </h1>
          {aside}
        </div>
        {chips && <div className="mt-2 flex flex-wrap items-center gap-1.5">{chips}</div>}
      </div>
      {actions && <div className="flex items-center gap-2 max-sm:basis-full max-sm:pl-14">{actions}</div>}
    </div>
  )
}
