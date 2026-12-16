import { cn } from "@/lib/utils"

// ToggleSwitch is a controlled on/off switch. Brand track when on, muted when
// off; a sliding white thumb. Accessible via role="switch" + aria-checked.
export function ToggleSwitch({
  checked,
  onChange,
  id,
  disabled,
  "aria-label": ariaLabel,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  id?: string
  disabled?: boolean
  "aria-label"?: string
}) {
  return (
    <button
      type="button"
      role="switch"
      id={id}
      aria-label={ariaLabel}
      aria-checked={checked}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "group/switch relative inline-flex h-6 w-11 shrink-0 items-center rounded-full outline-none transition-[background-color,box-shadow] hover:ring-4 hover:ring-ring/15 focus-visible:ring-3 focus-visible:ring-ring/50 disabled:opacity-50 disabled:hover:ring-0",
        checked ? "bg-primary hover:bg-primary/88" : "bg-input hover:bg-foreground/22",
      )}
    >
      <span
        className={cn(
          "inline-block size-5 rounded-full bg-background shadow-lift transition-transform group-hover/switch:shadow-lift-drop",
          checked ? "translate-x-5" : "translate-x-0.5 dark:bg-foreground/70",
        )}
      />
    </button>
  )
}
