import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { keepNetwork, onNetworkChange } from "@/lib/keep-network"

const pending = { summary: "LAN 10.42.0.1/24 on end0", deadline: "" }

describe("keepNetwork", () => {
  const fetch = vi.fn()
  beforeEach(() => {
    vi.useFakeTimers()
    fetch.mockReset()
    vi.stubGlobal("fetch", fetch)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  const cut = "cut"
  it.each([
    { given: "a server within reach", then: "it is kept", answers: [200], states: ["kept"] },
    { given: "a network that comes back", then: "it is kept later", answers: [cut, 502, 200], states: ["lost", "kept"] },
    { given: "a server lost until it took the change back", then: "it says so", answers: [cut, cut, 404], states: ["lost", "undone"] },
    { given: "another page that kept it", then: "nothing is claimed", answers: [404], states: ["gone"] },
    { given: "a session that ended", then: "it stops", answers: [401], states: ["gone"] },
  ])("GIVEN $given: WHEN a change is applied -> THEN $then", async ({ answers, states }) => {
    for (const a of answers) {
      if (a === cut) fetch.mockRejectedValueOnce(new TypeError("Failed to fetch"))
      else fetch.mockResolvedValueOnce({ status: a })
    }
    const seen: string[] = []
    const off = onNetworkChange((c) => seen.push(c.state))
    void keepNetwork("opi5", pending)
    void keepNetwork("opi5", pending) // the page's next poll
    await vi.advanceTimersByTimeAsync(2900)
    expect(fetch).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(20000)
    expect(seen).toEqual(states)
    expect(fetch).toHaveBeenCalledTimes(answers.length)
    expect(fetch.mock.calls[0]).toMatchObject(["/api/gateway/confirm", { method: "POST", headers: { "X-Cortex-Node": "opi5" } }])
    off()
  })

  it("GIVEN nothing pending: WHEN the page loads -> THEN nothing is asked", async () => {
    void keepNetwork("", null)
    await vi.advanceTimersByTimeAsync(10000)
    expect(fetch).not.toHaveBeenCalled()
  })
})
