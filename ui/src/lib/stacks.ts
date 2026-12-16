// stacks.ts - pure helpers for the stack editor: the .env file as rows, and
// how a check reads.
import type { Container, ServerAddress, ServiceTuning, StackCheck, StackService } from "./types"

export interface EnvRow {
  /** Its line in the file, from 0. */
  line: number
  name: string
  /** As written, quotes included. */
  value: string
}

const ENV_LINE = /^\s*(?:export\s+)?([A-Za-z_][\w.-]*)\s*=(.*)$/

// envRows lists the variables of a .env file; comments and blank lines stay
// in the text only.
export function envRows(text: string): EnvRow[] {
  return text.split("\n").flatMap((l, line) => {
    const m = ENV_LINE.exec(l)
    return m ? [{ line, name: m[1], value: m[2].trim() }] : []
  })
}

// setEnvRow rewrites one line; the rest of the file is untouched.
export function setEnvRow(text: string, line: number, name: string, value: string): string {
  return text.split("\n").map((l, i) => (i === line ? `${name}=${value}` : l)).join("\n")
}

export function removeEnvRow(text: string, line: number): string {
  return text.split("\n").filter((_, i) => i !== line).join("\n")
}

export function addEnvRow(text: string, name: string, value: string): string {
  return `${text && !text.endsWith("\n") ? `${text}\n` : text}${name}=${value}\n`
}

// SECRET_NAME is a variable whose value the table hides (the server's own
// rule, internal/containers/secrets.go).
export const SECRET_NAME = /(pass(wd|word|phrase)?|secret|token|api_?key|private_?key|access_?key|credential|auth|_key|^key|_pwd|^pwd_)/i

// STACK_NAME is what Compose takes as a project name.
export const STACK_NAME = /^[a-z0-9][a-z0-9_-]{0,62}$/

const CHANGE: Record<string, string> = {
  create: "New", recreate: "Replaced", start: "Started", same: "No change", remove: "Removed",
}
export const changeLabel = (s: StackService) => CHANGE[s.change] ?? s.change

// deployable: nothing in the check stops a deploy.
export function deployable(c: StackCheck | null): boolean {
  return c !== null && !c.error && !c.notes.some((n) => n.stop)
}

// updatable lists the services that run an older image than their registry
// has.
export function updatable(list: Container[]): string[] {
  return [...new Set(list.filter((c) => c.update).map((c) => c.service ?? c.name))]
}

// reachOptions is who can be let reach a port. An address the file has and
// the server does not stays in the list.
export function reachOptions(addresses: ServerAddress[], now: string): { value: string; label: string }[] {
  const out = [
    { value: "", label: "Every network" },
    { value: "127.0.0.1", label: "This server only" },
    ...addresses.map((a) => ({ value: a.address, label: `${a.vpn ? "VPN only" : "One network only"} (${a.address}, ${a.interface})` })),
  ]
  return out.some((o) => o.value === now) ? out : [...out, { value: now, label: `${now}, not an address of this server` }]
}

// tuned is the services that changed, each whole.
export function tuned(was: ServiceTuning[], now: ServiceTuning[]): ServiceTuning[] {
  return now.filter((s, i) => JSON.stringify(s) !== JSON.stringify(was[i]))
}
