import { fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { DateCard, monthGrid } from "./date-card"

describe("monthGrid", () => {
  const testCases = [
    { given: "December 2026 (starts on a Tuesday, 31 days)", year: 2026, month: 11, weeks: 5, first: [null, null, 1, 2, 3, 4, 5], last: 31 },
    { given: "February 2026 (starts on a Sunday, 28 days)", year: 2026, month: 1, weeks: 4, first: [1, 2, 3, 4, 5, 6, 7], last: 28 },
    { given: "February 2028 (leap year, starts on a Tuesday)", year: 2028, month: 1, weeks: 5, first: [null, null, 1, 2, 3, 4, 5], last: 29 },
  ]
  it.each(testCases)("GIVEN $given: WHEN laid out -> THEN $weeks weeks, Sunday first, ending on $last", ({ year, month, weeks, first, last }) => {
    const grid = monthGrid(year, month)
    expect(grid).toHaveLength(weeks)
    expect(grid[0]).toEqual(first)
    expect(Math.max(...grid.flat().map((d) => d ?? 0))).toBe(last)
    expect(grid.every((w) => w.length === 7)).toBe(true)
  })
})

describe("DateCard", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 11, 6, 19, 1))
  })
  afterEach(() => vi.useRealTimers())

  const navCases = [
    { given: "December 2026", when: "Next month is clicked", clicks: ["Next month"], then: "January 2027 shows, no day marked", title: "January 2027", marked: null },
    { given: "December 2026", when: "Previous month is clicked", clicks: ["Previous month"], then: "November 2026 shows", title: "November 2026", marked: null },
    { given: "December 2026", when: "nothing is clicked", clicks: [], then: "today is marked", title: "December 2026", marked: "6" },
  ]
  it.each(navCases)("GIVEN $given: WHEN $when -> THEN $then", ({ clicks, title, marked }) => {
    render(<DateCard />)
    for (const c of clicks) fireEvent.click(screen.getByLabelText(c))
    expect(screen.getByTestId("calendar-title").textContent).toBe(title)
    const today = document.querySelector("[aria-current=date]")
    expect(today?.textContent ?? null).toBe(marked)
  })

  it("GIVEN another month shown: WHEN the month name is clicked -> THEN it comes back to today", () => {
    render(<DateCard />)
    fireEvent.click(screen.getByLabelText("Next month"))
    fireEvent.click(screen.getByTestId("calendar-title"))
    expect(screen.getByTestId("calendar-title").textContent).toBe("December 2026")
    expect(document.querySelector("[aria-current=date]")?.textContent).toBe("6")
  })
})
