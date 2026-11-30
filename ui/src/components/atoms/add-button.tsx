import { Icon, PlusIcon } from "@/lib/icons"

import { Button } from "@/components/ui/button"

// AddButton is the compact "+" affordance cards use to open a create dialog.
export function AddButton({
  label,
  onClick,
}: {
  label: string
  onClick: () => void
}) {
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={label}
      onClick={onClick}
      className="size-7 rounded-lg text-muted-foreground hover:text-foreground"
    >
      <Icon icon={PlusIcon} size={16} strokeWidth={2} />
    </Button>
  )
}
