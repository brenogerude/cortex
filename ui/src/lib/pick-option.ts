import { fireEvent, screen, within } from "@testing-library/react"

// Test helpers for ui/select: open a drop-down and read or pick from its menu.
export async function openOptions(trigger: HTMLElement): Promise<HTMLElement[]> {
  if (trigger.getAttribute("aria-expanded") !== "true") {
    fireEvent.mouseDown(trigger)
    fireEvent.click(trigger)
  }
  return within(await screen.findByRole("listbox")).getAllByRole("option")
}

export async function pickOption(trigger: HTMLElement, label: string): Promise<void> {
  const option = (await openOptions(trigger)).find((o) => o.textContent === label)
  if (!option) throw new Error(`no option "${label}"`)
  fireEvent.pointerDown(option)
  fireEvent.mouseMove(option)
  fireEvent.click(option)
}
