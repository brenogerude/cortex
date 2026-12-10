import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

const shown = vi.hoisted(() => ({ n: 0, success: vi.fn(), error: vi.fn() }))
vi.mock("@/lib/toast", () => ({
  toastCount: () => shown.n,
  toast: { success: shown.success, error: shown.error },
}))

import { afterSettle, installPending, track } from "./pending"

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } })
}

let uninstall: () => void
let btn: HTMLButtonElement
beforeEach(() => {
  vi.useFakeTimers()
  shown.n = 0
  shown.success.mockReset()
  shown.error.mockReset()
  uninstall = installPending()
  btn = document.createElement("button")
  btn.textContent = "Create"
  document.body.appendChild(btn)
})
afterEach(() => {
  uninstall()
  btn.remove()
  vi.useRealTimers()
})

describe("track", () => {
  const testCases = [
    { given: "a click on Create", when: "a POST succeeds and the screen shows no toast", then: "a plain success toast is shown", method: "POST", res: json(200, { steps: [] }), own: false, success: "Create: done", error: "" },
    { given: "a click on Create", when: "a POST fails and the screen shows no toast", then: "the server's error is toasted", method: "POST", res: json(409, { error: "Documents already exists" }), own: false, success: "", error: "Documents already exists" },
    { given: "a click on Create", when: "a POST succeeds and the screen toasts itself", then: "no second toast", method: "POST", res: json(200, {}), own: true, success: "", error: "" },
    { given: "a click on Review plan", when: "the POST is a dry run", then: "no toast: nothing changed", method: "POST", res: json(200, { dryRun: true }), own: false, success: "", error: "" },
    { given: "a click on Refresh", when: "only a GET runs", then: "no toast", method: "GET", res: json(200, {}), own: false, success: "", error: "" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ method, res, own, success, error }) => {
    btn.click()
    let resolve!: (r: Response) => void
    const req = track(method, "/api/pools/x/subvolumes", new Promise<Response>((r) => (resolve = r)))
    expect(btn.hasAttribute("data-pending")).toBe(true)
    resolve(res)
    await req
    await vi.advanceTimersByTimeAsync(0)
    expect(btn.hasAttribute("data-pending")).toBe(false)
    if (own) shown.n++
    await vi.advanceTimersByTimeAsync(1000)
    if (success) expect(shown.success).toHaveBeenCalledWith(success)
    else expect(shown.success).not.toHaveBeenCalled()
    if (error) expect(shown.error).toHaveBeenCalledWith("Create failed", error)
    else expect(shown.error).not.toHaveBeenCalled()
  })

  it("GIVEN no recent click: WHEN a request runs (a poll) -> THEN no button spins and no toast", async () => {
    btn.click()
    await vi.advanceTimersByTimeAsync(1000)
    await track("POST", "/api/x", Promise.resolve(json(200, {})))
    await vi.advanceTimersByTimeAsync(1000)
    expect(btn.hasAttribute("data-pending")).toBe(false)
    expect(shown.success).not.toHaveBeenCalled()
  })
})

describe("afterSettle", () => {
  const testCases = [
    { given: "no request open", when: "a toast is asked for", then: "it shows once the screen had time to render", reloadAt: -1, answerAt: 0, notBefore: 150, by: 200 },
    { given: "a reload that answers at 500 ms", when: "a toast is asked for", then: "it waits for the reload", reloadAt: 10, answerAt: 500, notBefore: 600, by: 700 },
    { given: "a poll that never answers", when: "a toast is asked for", then: "it still shows after the cap", reloadAt: 10, answerAt: -1, notBefore: 2900, by: 3200 },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ reloadAt, answerAt, notBefore, by }) => {
    const fn = vi.fn()
    afterSettle(fn)
    let answer: ((r: Response) => void) | undefined
    if (reloadAt >= 0) {
      await vi.advanceTimersByTimeAsync(reloadAt)
      void track("GET", "/api/pools", new Promise<Response>((r) => (answer = r)))
      if (answerAt >= 0) setTimeout(() => answer?.(json(200, {})), answerAt - reloadAt)
    }
    await vi.advanceTimersByTimeAsync(notBefore - Math.max(reloadAt, 0))
    expect(fn).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(by - notBefore)
    expect(fn).toHaveBeenCalledTimes(1)
    answer?.(json(200, {}))
  })
})
