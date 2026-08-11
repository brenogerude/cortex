import { render } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { StatusDot } from "./status-dot"
import { StatusBadge } from "./status-badge"

// The dot is decorative, so it carries no role or text to query by. These tests
// walk the two spans directly: the outer wrapper owns the size, the inner span
// paints the fill and must stretch to whatever the wrapper was given.
function spans(container: HTMLElement): HTMLElement[] {
  return [...container.querySelectorAll("span")] as HTMLElement[]
}

describe("StatusDot", () => {
  it("paints the fill at size-full so the wrapper's size wins", () => {
    const { container } = render(<StatusDot tone="ok" />)
    const [wrapper, fill] = spans(container)
    expect(wrapper.className).toContain("size-2.5")
    // The regression guard: a hardcoded size-2.5 here ignored the caller.
    expect(fill.className).toContain("size-full")
    expect(fill.className).not.toContain("size-2.5")
  })

  it("keeps its default size when the caller passes none", () => {
    const { container } = render(<StatusDot tone="ok" />)
    expect(spans(container)[0].className).toContain("size-2.5")
  })

  it("lets a caller override the size, and the fill follows it", () => {
    const { container } = render(
      <StatusDot tone="ok" className="size-[5px]" />,
    )
    const [wrapper, fill] = spans(container)
    expect(wrapper.className).toContain("size-[5px]")
    // tailwind-merge must drop the default rather than keep both.
    expect(wrapper.className).not.toContain("size-2.5")
    expect(fill.className).toContain("size-full")
  })

  it("renders a ping halo only when pulse is set", () => {
    const plain = render(<StatusDot tone="live" />)
    expect(spans(plain.container)).toHaveLength(2)
    const pulsing = render(<StatusDot tone="live" pulse />)
    expect(spans(pulsing.container)).toHaveLength(3)
  })

  it("gives the badge a 5px dot rather than a 10px rounded rect", () => {
    // StatusBadge is the caller that exposed the bug.
    const { container } = render(<StatusBadge tone="ok">healthy</StatusBadge>)
    const dot = spans(container).find((s) =>
      s.className.includes("size-[5px]"),
    )
    expect(dot).toBeDefined()
    const fill = [...(dot as HTMLElement).querySelectorAll("span")].at(-1)
    expect(fill?.className).toContain("size-full")
  })
})
