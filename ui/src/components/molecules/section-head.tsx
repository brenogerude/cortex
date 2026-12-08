import type { ReactNode } from "react"

import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import type { IconGlyph } from "@/lib/icons"

// SectionHead is the title row of a panel: its tile, name, a quiet line under
// it, and whatever sits on the right (a state badge, an add button).
export function SectionHead({ icon, hue, title, sub, children }: {
  icon: IconGlyph
  hue: TileHue
  title: string
  sub?: string
  children?: ReactNode
}) {
  return (
    <header className="flex items-center gap-2.5">
      <GlyphTile icon={icon} hue={hue} />
      <div className="min-w-0 flex-1">
        <h2 className="truncate text-sm leading-5 font-medium text-foreground">{title}</h2>
        {sub && <p className="micro truncate">{sub}</p>}
      </div>
      {children}
    </header>
  )
}
