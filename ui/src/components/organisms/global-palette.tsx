import { useMemo } from "react"
import { useLocation } from "react-router-dom"

import { CommandPalette, type PaletteItem } from "@/components/organisms/command-palette"
import { useNode } from "@/hooks/use-node"
import { ChipIcon, DatabaseIcon, ServerStackIcon } from "@/lib/icons"
import { navEntry, sectionPlace } from "@/lib/node"
import { SECTIONS } from "@/lib/sections"

// ZONES are the Dashboard's own jump targets; ids live on its zone wrappers,
// so they are offered only while the Dashboard is open.
const ZONES: PaletteItem[] = [
  { name: "Resources", sel: "#zone-resources", hint: "Dashboard", icon: ChipIcon, hue: "purple", keywords: ["CPU", "Memory", "GPU", "Load"] },
  { name: "Storage overview", sel: "#zone-storage", hint: "Dashboard", icon: DatabaseIcon, hue: "blue", keywords: ["Disk usage", "Capacity", "Free space"] },
]

// GlobalPalette is the one command palette, mounted once for every screen:
// Cmd/Ctrl-K (or `/`) opens it anywhere. It searches the Dashboard, its
// zones while it is open, and every Control Panel section this node can
// show, by name or by any of the section's keywords (SMB or SFTP find File
// Services). A section the sidebar greys out is still found, dimmed, with
// the sidebar's reason, so a search for SMB on a node without the storage
// module says why instead of finding nothing.
export function GlobalPalette() {
  const node = useNode()
  const { pathname } = useLocation()
  const items = useMemo<PaletteItem[]>(
    () => [
      { name: "Dashboard", to: "/", hint: "Dashboard", icon: ServerStackIcon, hue: "purple", keywords: ["Home", "Overview"] },
      ...(pathname === "/" ? ZONES : []),
      ...SECTIONS.filter((s) => sectionPlace(node, s.to) !== "absent").map((s) => {
        const entry = navEntry(node, s.to)
        return {
          name: s.label,
          to: `/control-panel/${s.to}`,
          hint: s.group,
          icon: s.icon,
          hue: s.hue,
          keywords: s.keywords,
          disabled: entry.clickable ? undefined : entry.hint,
        }
      }),
    ],
    [node, pathname],
  )
  return <CommandPalette items={items} placeholder="Search Cortex..." />
}
