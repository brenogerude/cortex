import { createContext, useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"

// HeaderActionsSlot is the element in the Control Panel's top bar, before
// search (ControlPanelShell provides it), where a page puts its own actions.
export const HeaderActionsSlot = createContext<HTMLElement | null>(null)

// HeaderActions renders a page's actions (Refresh) in the top bar, at the
// right next to search. Outside the shell (a test, another layout)
// they stay in place, right-aligned.
export function HeaderActions({ children }: { children: ReactNode }) {
  const slot = useContext(HeaderActionsSlot)
  if (slot) return createPortal(children, slot)
  return <div className="flex justify-end gap-2">{children}</div>
}
