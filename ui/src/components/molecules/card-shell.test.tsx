import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { CardShell } from "./card-shell"

describe("CardShell", () => {
  it("renders title, subtitle, status and children", () => {
    render(
      <CardShell
        title="System Health"
        subtitle="host telemetry"
        status={{ tone: "ok", label: "healthy" }}
      >
        <p>body content</p>
      </CardShell>,
    )
    expect(
      screen.getByRole("heading", { name: "System Health" }),
    ).toBeDefined()
    expect(screen.getByText("host telemetry")).toBeDefined()
    expect(screen.getByText("healthy")).toBeDefined()
    expect(screen.getByText("body content")).toBeDefined()
  })

  it("renders no head glyph - the mock .phead is title plus badge only", () => {
    render(
      <CardShell title="Drives">
        <p>body</p>
      </CardShell>,
    )
    const head = screen.getByRole("heading", { name: "Drives" }).parentElement
      ?.parentElement as HTMLElement
    expect(head.querySelectorAll(":scope > svg")).toHaveLength(0)
  })

  it("renders no in-card freshness stamp", () => {
    const { container } = render(
      <CardShell title="Scrub">
        <p>body</p>
      </CardShell>,
    )
    // The stamp lives in DashboardFooter now. "never" was the old default the
    // cards printed because they never passed a slot.
    expect(container.textContent).not.toContain("never")
    expect(container.textContent).not.toMatch(/\bago\b/)
    expect(screen.queryByText("stale")).toBeNull()
  })

  it("omits the subtitle and the badge when not supplied", () => {
    render(
      <CardShell title="Mounts">
        <p>only body</p>
      </CardShell>,
    )
    const heading = screen.getByRole("heading", { name: "Mounts" })
    expect(heading.parentElement?.querySelectorAll("p")).toHaveLength(0)
  })

  it("renders an action node beside the status", () => {
    render(
      <CardShell title="Snapshots" action={<button>add</button>}>
        <p>body</p>
      </CardShell>,
    )
    expect(screen.getByRole("button", { name: "add" })).toBeDefined()
  })
})
