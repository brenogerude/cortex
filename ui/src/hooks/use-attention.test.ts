import { renderHook, waitFor } from "@testing-library/react"
import { expect, it, vi } from "vitest"

const getContainersOf = vi.hoisted(() => vi.fn())
vi.mock("@/lib/api", () => ({ getContainersOf }))

import type { NodeSummary } from "@/lib/types"

import { useAttention } from "./use-attention"

it("GIVEN two machines with containers and one that does not answer: WHEN read -> THEN only what needs a look is named", async () => {
  const n = (name: string, capabilities: string[]) => ({ name, host: name, hostname: name, self: false, simulated: false, role: "agent", state: "online", daemon: "", capabilities, baseline: [], latencyMs: 1 }) as unknown as NodeSummary
  getContainersOf.mockImplementation((t: string) => t === "b" ? Promise.reject(new Error("gone")) : Promise.resolve({ containers: [{ name: "ok" }, { name: "bad", attention: "Keeps crashing" }] }))
  const nodes = [n("a", ["containers"]), n("b", ["containers"]), n("c", ["storage"])]
  const { result } = renderHook(() => useAttention(nodes))
  await waitFor(() => expect(result.current).toEqual(["bad"]))
  expect(getContainersOf.mock.calls.map((c) => c[0])).toEqual(["a", "b"])
})
