import { fireEvent, render, screen } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { describe, expect, it } from "vitest"

import { CommandPalette, type PaletteItem } from "./command-palette"

const ITEMS: PaletteItem[] = [
  { name: "File Services", to: "/files", hint: "Storage", keywords: ["SMB", "SFTP"] },
  { name: "Scheduler", to: "/scheduler", hint: "Services", keywords: ["Cron"] },
  { name: "Firewall", to: "/firewall", hint: "Network", keywords: ["Port"], disabled: "Needs the Network module" },
]

function renderPalette() {
  render(
    <MemoryRouter initialEntries={["/"]}>
      <Routes>
        <Route path="/" element={<p>home</p>} />
        <Route path="/files" element={<p>files page</p>} />
        <Route path="/scheduler" element={<p>scheduler page</p>} />
        <Route path="/firewall" element={<p>firewall page</p>} />
      </Routes>
      <CommandPalette items={ITEMS} placeholder="Search Cortex..." />
    </MemoryRouter>,
  )
  fireEvent.keyDown(document, { key: "k", metaKey: true })
  return screen.getByPlaceholderText("Search Cortex...")
}

describe("CommandPalette", () => {
  const testCases = [
    { given: "a page found by keyword", when: "sftp is typed and Enter pressed", query: "sftp", reason: "Matches", page: "files page" },
    { given: "a page found by name", when: "sched is typed and Enter pressed", query: "sched", reason: null, page: "scheduler page" },
    { given: "a match that cannot open here", when: "port is typed and Enter pressed", query: "port", reason: "Needs the Network module", page: "home" },
  ]

  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $page shows", ({ query, reason, page }) => {
    const input = renderPalette()
    fireEvent.change(input, { target: { value: query } })
    if (reason) expect(screen.getByText(new RegExp(reason))).toBeTruthy()
    fireEvent.keyDown(input, { key: "Enter" })
    expect(screen.getByText(page)).toBeTruthy()
  })
})
