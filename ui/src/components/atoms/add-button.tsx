import { ActionButton } from "@/components/molecules/action-button"
import { PlusIcon } from "@/lib/icons"

// AddButton is the "+" action in a card's header that opens a create dialog.
// text is the short label it shows from sm up; label names it in full for
// screen readers and the tooltip.
export function AddButton({
  label,
  text,
  onClick,
}: {
  label: string
  text: string
  onClick: () => void
}) {
  return <ActionButton icon={PlusIcon} label={text} aria-label={label} title={label} onClick={onClick} />
}
