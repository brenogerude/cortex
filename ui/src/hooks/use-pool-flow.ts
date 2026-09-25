import { useEffect, useState } from "react"

import { PoolRunError, poolCandidates } from "@/lib/api"
import type { PoolCandidate, PoolResult } from "@/lib/types"

export type PoolStage = "form" | "review" | "done"

// usePoolFlow drives every pool action the same way: the form asks the server
// for a dry-run plan (the exact commands), the review shows it and asks for the
// typed confirmation, and only then the real run executes. A run that fails
// part-way still lands in "done" with its steps, so the failed command shows.
export function usePoolFlow(call: (dryRun: boolean, confirm: string) => Promise<PoolResult>) {
  const [stage, setStage] = useState<PoolStage>("form")
  const [plan, setPlan] = useState<PoolResult | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)

  async function review() {
    setBusy(true)
    setError("")
    try {
      setPlan(await call(true, ""))
      setStage("review")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  async function execute(confirm: string): Promise<boolean> {
    setBusy(true)
    setError("")
    try {
      setPlan(await call(false, confirm))
      setStage("done")
      return true
    } catch (e) {
      if (e instanceof PoolRunError) {
        setPlan(e.result)
        setStage("done")
      }
      setError(e instanceof Error ? e.message : String(e))
      return false
    } finally {
      setBusy(false)
    }
  }

  function back() {
    setStage("form")
    setError("")
  }

  return { stage, plan, error, busy, review, execute, back }
}

// useCandidates loads the disks a pool may use each time a dialog opens, so the
// eligibility (mounted, holds data) is read fresh, never from a stale card.
export function useCandidates(open: boolean) {
  const [list, setList] = useState<PoolCandidate[] | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    if (!open) return
    let live = true
    poolCandidates()
      .then((v) => live && setList(v.candidates))
      .catch((e) => live && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      live = false
    }
  }, [open])
  return { list, error }
}
