import { Select as SelectPrimitive } from "@base-ui/react/select"

import { CheckIcon, ChevronDownIcon, Icon } from "@/lib/icons"
import { cn } from "@/lib/utils"

export interface SelectOption<V extends string | number = string> {
  value: V
  label: string
  disabled?: boolean
}

// Select is the one drop-down of the UI, for picking one value of a short
// list: a field as tall as Input and Button, and a menu drawn by Cortex, not
// by the browser, so it looks the same on every system. It takes the width its
// className gives it (full by default); the menu is never narrower than it. A
// value with no option shows as it is.
export function Select<V extends string | number>({
  value,
  options,
  onChange,
  id,
  disabled,
  title,
  className,
  "aria-label": ariaLabel,
}: {
  value: V
  options: SelectOption<V>[]
  onChange: (value: V) => void
  id?: string
  disabled?: boolean
  title?: string
  className?: string
  "aria-label"?: string
}) {
  return (
    <SelectPrimitive.Root value={value} items={options} disabled={disabled} id={id}
      onValueChange={(v) => { if (v !== null && v !== value) onChange(v as V) }}>
      <SelectPrimitive.Trigger
        data-slot="select"
        aria-label={ariaLabel}
        title={title}
        className={cn(
          "inline-flex h-control w-full min-w-0 items-center gap-2 rounded-lg border border-input bg-card pr-2 pl-2.5 text-left text-sm text-foreground transition-colors outline-none select-none hover:bg-muted focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50 data-popup-open:bg-muted",
          className,
        )}
      >
        <span className="min-w-0 flex-1 truncate">{options.find((o) => o.value === value)?.label ?? String(value)}</span>
        <Icon icon={ChevronDownIcon} size={14} className="shrink-0 text-muted-foreground" />
      </SelectPrimitive.Trigger>
      <SelectPrimitive.Portal>
        <SelectPrimitive.Positioner align="start" sideOffset={4} alignItemWithTrigger={false} className="isolate z-50">
          <SelectPrimitive.Popup
            data-slot="select-menu"
            className="max-h-[min(20rem,var(--available-height))] max-w-[min(24rem,var(--available-width))] min-w-(--anchor-width) origin-(--transform-origin) overflow-y-auto rounded-xl bg-popover p-1 text-sm text-popover-foreground shadow-lift-hi outline-hidden duration-100 data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95"
          >
            <SelectPrimitive.List className="flex flex-col gap-0.5">
              {options.map((o) => (
                <SelectPrimitive.Item
                  key={o.value}
                  value={o.value}
                  label={o.label}
                  disabled={o.disabled}
                  className="flex min-h-control items-center gap-2 rounded-lg px-2.5 py-1 text-muted-foreground outline-none select-none data-disabled:opacity-50 data-highlighted:bg-muted data-highlighted:text-foreground data-selected:font-medium data-selected:text-foreground"
                >
                  <SelectPrimitive.ItemText className="min-w-0 flex-1">{o.label}</SelectPrimitive.ItemText>
                  <SelectPrimitive.ItemIndicator className="shrink-0 text-brand">
                    <Icon icon={CheckIcon} size={14} />
                  </SelectPrimitive.ItemIndicator>
                </SelectPrimitive.Item>
              ))}
            </SelectPrimitive.List>
          </SelectPrimitive.Popup>
        </SelectPrimitive.Positioner>
      </SelectPrimitive.Portal>
    </SelectPrimitive.Root>
  )
}
