import type { ComponentProps } from "react"

import { Button } from "@/components/ui/button"
import { Icon, type IconGlyph } from "@/lib/icons"
import { cn } from "@/lib/utils"

// ActionButton is a command in a page or panel header: an icon and a label
// in a bordered button. The page's one main action (create, add, register)
// is primary and filled in ink; every other one is outlined. Below sm the
// label hides and the button becomes a square icon, still named by the label
// for screen readers and the tooltip. spin turns the icon while it works.
export function ActionButton({
  icon,
  label,
  primary,
  spin,
  className,
  ...props
}: Omit<ComponentProps<typeof Button>, "children" | "variant" | "size"> & {
  icon: IconGlyph
  label: string
  primary?: boolean
  spin?: boolean
}) {
  return (
    <Button
      variant={primary ? "default" : "outline"}
      aria-label={label}
      title={label}
      className={cn("rounded-lg max-sm:aspect-square max-sm:px-0", className)}
      {...props}
    >
      <Icon icon={icon} size={15} className={spin ? "animate-spin" : undefined} />
      <span className="max-sm:hidden" aria-hidden>{label}</span>
    </Button>
  )
}
