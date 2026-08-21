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
})
