// pending.ts - feedback for every action, wired once instead of per screen.
//
// A click on a button (or menu item) arms it for a moment. Every request the
// API layer starts while it is armed is tied to that button: the button gets
// data-pending (a CSS spinner, see index.css) until the last of them settles.
// When an action that changed something ends and the screen showed no toast
// of its own, a plain success or error toast is shown for it, so no action
// ends silently.
import { toast, toastCount } from "@/lib/toast"

const ARM_MS = 400 // a request must start this soon after the click
const OWN_TOAST_MS = 700 // how long a screen gets to show its own toast

type Trigger = {
  el: HTMLElement
  label: string
  open: number // requests in flight
  writes: number // non-GET requests that changed something
  error: string // first failure, "" if none
  toasts: number // toast count when the click happened
}

let armed: Trigger | null = null
let disarm: ReturnType<typeof setTimeout> | undefined

function labelOf(el: HTMLElement): string {
  const text = (el.getAttribute("aria-label") || el.textContent || "").replace(/\s+/g, " ").trim()
  return text.length > 40 ? text.slice(0, 40) + "..." : text
}

function onClick(e: MouseEvent) {
  const el = (e.target as Element | null)?.closest?.("button, [role=menuitem], a[role=button]") as HTMLElement | null
  if (!el || el.hasAttribute("disabled") || el.getAttribute("aria-disabled") === "true") return
  armed = { el, label: labelOf(el), open: 0, writes: 0, error: "", toasts: toastCount() }
  clearTimeout(disarm)
  disarm = setTimeout(() => (armed = null), ARM_MS)
}

// installPending listens for clicks app-wide; it returns the uninstall.
export function installPending(): () => void {
  document.addEventListener("click", onClick, true)
  return () => document.removeEventListener("click", onClick, true)
}

// these paths change the session, or only read what they are sent: their
// screens give the feedback.
const quiet = new Set(["/api/login", "/api/logout", "/api/containers/stacks/check", "/api/containers/stacks/tune",
  "/api/updates/preview", "/api/moves/look", "/api/moves/check", "/api/moves/sizes", "/api/moves/pointers"])

async function outcome(res: Response): Promise<{ write: boolean; error: string }> {
  let body: { dryRun?: boolean; error?: string } = {}
  try {
    body = await res.clone().json()
  } catch {
    // not JSON: judge by status only
  }
  if (!res.ok) return { write: true, error: body?.error || `${res.status} ${res.statusText}`.trim() }
  if (body?.error) return { write: true, error: body.error }
  return { write: body?.dryRun !== true, error: "" }
}

function finish(t: Trigger) {
  t.el.removeAttribute("data-pending")
  t.el.removeAttribute("aria-busy")
  if (!t.writes && !t.error) return
  setTimeout(() => {
    if (toastCount() !== t.toasts) return // the screen said something itself
    const what = t.label || "Action"
    if (t.error) toast.error(`${what} failed`, t.error)
    else toast.success(`${what}: done`)
  }, OWN_TOAST_MS)
}

// inflight counts every request the API layer has open, armed or not, so a
// success toast can wait for the screen's reload (see afterSettle).
let inflight = 0
let idle: Array<() => void> = []

const SETTLE_START_MS = 60 // a reload starts right after its action resolves
const SETTLE_RENDER_MS = 120 // its body is parsed and rendered after the response
const SETTLE_MAX_MS = 3000 // background polls never hold a toast longer

// afterSettle runs fn once the requests the screen starts after an action
// (its reload) have answered and rendered, so a toast never announces a
// change the screen does not show yet.
export function afterSettle(fn: () => void) {
  let done = false
  const run = () => {
    if (done) return
    done = true
    setTimeout(fn, SETTLE_RENDER_MS)
  }
  setTimeout(run, SETTLE_MAX_MS)
  setTimeout(() => (inflight === 0 ? run() : idle.push(run)), SETTLE_START_MS)
}

function settled() {
  if (--inflight > 0) return
  const waiting = idle
  idle = []
  waiting.forEach((f) => f())
}

// track ties one request to the armed trigger, if any. The API layer calls it
// for every request it sends; with nothing armed it changes nothing.
export function track(method: string, path: string, req: Promise<Response>): Promise<Response> {
  inflight++
  req.then(settled, settled)
  const t = armed
  if (!t) return req
  t.open++
  t.el.setAttribute("data-pending", "")
  t.el.setAttribute("aria-busy", "true")
  const write = method !== "GET" && !quiet.has(path.split("?")[0])
  req
    .then(async (res) => {
      if (!write) return
      const o = await outcome(res)
      if (o.write) t.writes++
      if (o.error && !t.error) t.error = o.error
    })
    .catch((e: unknown) => {
      if (write && !t.error) t.error = e instanceof Error ? e.message : String(e)
    })
    .finally(() => {
      if (--t.open === 0) finish(t)
    })
  return req
}
