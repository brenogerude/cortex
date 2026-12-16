import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { openOptions, pickOption } from "@/lib/pick-option"
import { Select } from "./select"

afterEach(cleanup)

const options = [
  { value: 0, label: "WAN" },
  { value: 1, label: "Office" },
  { value: 2, label: "Old", disabled: true },
]

describe("Select", () => {
  const testCases = [
    { given: "WAN picked", when: "Office is picked", then: "the caller gets its value", value: 0, pick: "Office", want: [[1]] },
    { given: "WAN picked", when: "WAN is picked again", then: "nothing changes", value: 0, pick: "WAN", want: [] },
    { given: "WAN picked", when: "a disabled option is clicked", then: "nothing changes", value: 0, pick: "Old", want: [] },
    { given: "Office picked", when: "the value 0 is picked", then: "zero is passed, not dropped", value: 1, pick: "WAN", want: [[0]] },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ value, pick, want }) => {
    const onChange = vi.fn()
    render(<Select aria-label="Route" value={value} options={options} onChange={onChange} />)
    await pickOption(screen.getByLabelText("Route"), pick)
    expect(onChange.mock.calls).toEqual(want)
  })

  it("GIVEN a label and an empty value: WHEN opened -> THEN the label names it, the text shows and the pick is marked", async () => {
    render(<><label htmlFor="r">Goes out by</label><Select id="r" value="" options={[{ value: "", label: "WAN" }, { value: "a", label: "A" }]} onChange={() => {}} /></>)
    const trigger = screen.getByLabelText("Goes out by")
    expect(trigger.textContent).toBe("WAN")
    const list = await openOptions(trigger)
    expect(list.map((o) => o.getAttribute("aria-selected"))).toEqual(["true", "false"])
    fireEvent.keyDown(list[0], { key: "Escape" })
    await waitFor(() => expect(screen.queryByRole("listbox")).toBeNull())
  })

  it("GIVEN it is disabled: WHEN clicked -> THEN no menu opens", () => {
    render(<Select aria-label="Route" value={0} options={options} disabled onChange={() => {}} />)
    fireEvent.mouseDown(screen.getByLabelText("Route"))
    fireEvent.click(screen.getByLabelText("Route"))
    expect(screen.queryByRole("listbox")).toBeNull()
  })
})
