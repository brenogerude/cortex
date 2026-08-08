import { fireEvent, render, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

const api = vi.hoisted(() => ({ refresh: vi.fn() }))
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<object>()), ...api }))
const toast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock("@/lib/toast", () => ({ toast }))

import { RefreshButton } from "./refresh-button"

describe("RefreshButton", () => {
  beforeEach(() => vi.clearAllMocks())

  it.each([
    { given: "a refresh that finishes", result: () => Promise.resolve(), toastKind: "success" as const },
    { given: "a refresh that times out", result: () => Promise.reject(new Error("504")), toastKind: "error" as const },
  ])("GIVEN $given: WHEN Refresh is clicked -> THEN it calls the API once and shows a $toastKind toast", async ({ result, toastKind }) => {
    let finish: () => void = () => {}
    api.refresh.mockImplementation(() => new Promise<void>((res, rej) => { finish = () => result().then(res, rej) }))
    render(<RefreshButton lastRun="2026-11-15T15:00:00Z" />)
    fireEvent.click(screen.getByRole("button", { name: /Refresh/ }))
    const busy = await screen.findByRole("button", { name: /Refreshing/ })
    expect((busy as HTMLButtonElement).disabled).toBe(true)
    finish()
    await waitFor(() => expect(toast[toastKind]).toHaveBeenCalled())
    expect(api.refresh).toHaveBeenCalledTimes(1)
    expect((screen.getByRole("button", { name: "Refresh" }) as HTMLButtonElement).disabled).toBe(false)
  })

  it.each([
    { given: "a card that has run", lastRun: "2026-11-15T15:00:00Z", shown: true },
    { given: "a card that never ran", lastRun: undefined, shown: false },
  ])("GIVEN $given: WHEN rendered -> THEN the last-run time shows is $shown", ({ lastRun, shown }) => {
    render(<RefreshButton lastRun={lastRun} />)
    expect(screen.queryByTestId("last-run") !== null).toBe(shown)
  })
})
