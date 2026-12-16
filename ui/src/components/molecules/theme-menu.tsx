import { useState } from "react"

import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { CheckIcon, Icon, MonitorIcon, MoonIcon, SunIcon, type IconGlyph } from "@/lib/icons"
import { setTheme, useDark, useTheme, type ThemeChoice } from "@/lib/theme"

const CHOICES: { value: ThemeChoice; label: string; icon: IconGlyph }[] = [
  { value: "light", label: "Light", icon: SunIcon },
  { value: "dark", label: "Dark", icon: MoonIcon },
  { value: "system", label: "System", icon: MonitorIcon },
]

// ThemeMenu picks the colors of this browser: always light, always dark, or
// as the system is.
export function ThemeMenu() {
  const [open, setOpen] = useState(false)
  const choice = useTheme()
  const dark = useDark()
  const label = `Theme: ${CHOICES.find((c) => c.value === choice)?.label}`
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={<Button variant="outline" size="icon" className="rounded-lg" />} aria-label={label} title={label}>
        <Icon icon={dark ? MoonIcon : SunIcon} size={15} />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-40 gap-0.5 p-1" role="radiogroup" aria-label="Theme">
        {CHOICES.map((c) => (
          <button key={c.value} type="button" role="radio" aria-checked={c.value === choice}
            className="flex min-h-control w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50"
            onClick={() => {
              setTheme(c.value)
              setOpen(false)
            }}>
            <Icon icon={c.icon} size={16} className="text-muted-foreground" />
            <span className="flex-1">{c.label}</span>
            {c.value === choice && <Icon icon={CheckIcon} size={15} className="text-brand" />}
          </button>
        ))}
      </PopoverContent>
    </Popover>
  )
}
