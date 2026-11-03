// link-health.ts - SATA link errors (SMART attr 199) as the UI judges them:
// any rise above the baseline Cortex keeps is a problem, worse while it is
// still rising.
import type { DiskLinkErrors } from "./types"

export const RECENT_MS = 24 * 3600 * 1000

// linkSeverity is "bad" when the count rose in the last 24 h, "warn" when it
// rose earlier and was not reset since, "" when the link is clean.
export function linkSeverity(le: DiskLinkErrors, now = Date.now()): "" | "warn" | "bad" {
  if (!le.tracked || le.since <= 0) return ""
  const rise = le.lastRiseAt ? Date.parse(le.lastRiseAt) : 0
  return rise && now - rise < RECENT_MS ? "bad" : "warn"
}
