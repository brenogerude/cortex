import { afterEach, describe, expect, it, vi } from "vitest"

import { AuthError, RateLimitError, login, logout, me, onUnauthorized, refresh } from "./api"

type Reply = { status: number; body?: unknown; headers?: Record<string, string> }

function stubFetch(reply: Reply) {
  const calls: { url: string; method: string }[] = []
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ url, method: init?.method ?? "GET" })
      const body = reply.body === undefined ? null : JSON.stringify(reply.body)
      return new Response(body, { status: reply.status, headers: reply.headers })
    }),
  )
  return calls
}

afterEach(() => vi.unstubAllGlobals())

describe("session calls", () => {
  const testCases = [
    {
      given: "valid credentials",
      when: "login is called",
      then: "it resolves with the user and reports no sign-out",
      reply: { status: 200, body: { user: "alice" } },
      run: () => login("alice", "pw", true),
      expected: { user: "alice" },
      error: null,
      signedOut: 0,
      url: "/api/login",
    },
    {
      given: "wrong credentials",
      when: "login is called",
      then: "it throws AuthError and does not flip to signed out",
      reply: { status: 401, body: { error: "invalid username or password" } },
      run: () => login("alice", "bad", false),
      expected: undefined,
      error: AuthError,
      signedOut: 0,
      url: "/api/login",
    },
    {
      given: "a throttled login",
      when: "login is called",
      then: "it throws RateLimitError carrying the wait",
      reply: { status: 429, body: { error: "too many attempts", retryAfter: 42 }, headers: { "Retry-After": "42" } },
      run: () => login("alice", "bad", false),
      expected: undefined,
      error: RateLimitError,
      signedOut: 0,
      url: "/api/login",
    },
    {
      given: "an expired session",
      when: "another call gets a 401",
      then: "the app flips to signed out",
      reply: { status: 401, body: { error: "unauthorized" } },
      run: () => refresh(),
      expected: undefined,
      error: null,
      signedOut: 1,
      url: "/api/refresh",
    },
    {
      given: "no session",
      when: "me is called",
      then: "it resolves null and flips to signed out",
      reply: { status: 401, body: { error: "unauthorized" } },
      run: () => me(),
      expected: null,
      error: null,
      signedOut: 1,
      url: "/api/me",
    },
    {
      given: "a live session",
      when: "me is called",
      then: "it names the user",
      reply: { status: 200, body: { user: "alice" } },
      run: () => me(),
      expected: { user: "alice" },
      error: null,
      signedOut: 0,
      url: "/api/me",
    },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then", async ({ reply, run, expected, error, signedOut, url }) => {
    const calls = stubFetch(reply)
    const cb = vi.fn()
    const off = onUnauthorized(cb)
    try {
      if (error) {
        await expect(run()).rejects.toBeInstanceOf(error)
      } else {
        expect(await run()).toEqual(expected)
      }
      expect(cb).toHaveBeenCalledTimes(signedOut)
      expect(calls.map((c) => c.url)).toEqual([url])
    } finally {
      off()
    }
  })

  it("GIVEN a throttled login: WHEN login is called -> THEN the error names the server's wait in seconds", async () => {
    stubFetch({ status: 429, body: { error: "too many attempts", retryAfter: 42 } })
    const err = await login("alice", "bad", false).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(RateLimitError)
    expect((err as RateLimitError).retryAfter).toBe(42)
  })
})

describe("logout", () => {
  const testCases = [
    { given: "a signed-in user", when: "Sign out is chosen", then: "it posts /api/logout", all: false, url: "/api/logout" },
    { given: "a signed-in user", when: "Sign out everywhere is chosen", then: "it posts /api/logout?all=1", all: true, url: "/api/logout?all=1" },
  ]
  it.each(testCases)("GIVEN $given: WHEN $when -> THEN $then and clears the storages", async ({ all, url }) => {
    const calls = stubFetch({ status: 200 })
    // Node's own (file-less) localStorage shadows jsdom's here; stub both.
    const local = new Map([["k", "v"]])
    const session = new Map([["k", "v"]])
    vi.stubGlobal("localStorage", { clear: () => local.clear(), getItem: () => null })
    vi.stubGlobal("sessionStorage", { clear: () => session.clear() })
    await logout(all)
    expect(calls).toEqual([{ url, method: "POST" }])
    expect([local.size, session.size]).toEqual([0, 0])
  })
})
