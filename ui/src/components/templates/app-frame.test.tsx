import { render, screen } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { describe, expect, it } from "vitest"

import { AppFrame } from "./app-frame"

describe("AppFrame", () => {
  const cases = [
    { given: "the master", then: "a tipped crown sits on the mark", role: "master", badge: "Master", tipped: true },
    { given: "a joined node", then: "a link sits on the mark", role: "agent", badge: "Node", tipped: false },
    { given: "the role not known yet", then: "no badge", role: undefined, badge: "", tipped: false },
  ]
  it.each(cases)("GIVEN $given: WHEN the top bar renders -> THEN $then", ({ role, badge, tipped }) => {
    render(<MemoryRouter><AppFrame role={role}><p>body</p></AppFrame></MemoryRouter>)
    const el = screen.queryByTestId("role-badge")
    if (!badge) {
      expect(el).toBeNull()
      return
    }
    expect(el?.getAttribute("aria-label")).toBe(badge)
    expect(el?.className.includes("rotate-45")).toBe(tipped)
  })

  const crumbCases = [
    { given: "crumbs", then: "they follow the surface links", crumbs: <span>Storage</span>, want: "Storage" },
    { given: "no crumbs", then: "no breadcrumb row", crumbs: undefined, want: null },
  ]
  it.each(crumbCases)("GIVEN $given: WHEN the top bar renders -> THEN $then", ({ crumbs, want }) => {
    render(<MemoryRouter><AppFrame crumbs={crumbs}><p>body</p></AppFrame></MemoryRouter>)
    expect(screen.queryByTestId("crumbs")?.textContent ?? null).toBe(want)
  })

  it("GIVEN any screen: WHEN the top bar renders -> THEN the mark is the only way home and no surface links remain", () => {
    render(<MemoryRouter><AppFrame><p>body</p></AppFrame></MemoryRouter>)
    const links = screen.getAllByRole("link")
    expect(links.map((a) => a.getAttribute("aria-label"))).toEqual(["Dashboard"])
    expect(links[0].getAttribute("href")).toBe("/")
  })
})
