import type { AccountGroup, AccountsData, AccountUser, SSHAccess, SSHKey } from "@/lib/types"

// The views of the Users and Groups page. System ones belong to packages.
export type AccountView = "people" | "groups" | "system" | "system-groups"

export const ACCOUNT_VIEWS: { key: AccountView; label: string }[] = [
  { key: "people", label: "Users" },
  { key: "groups", label: "Groups" },
  { key: "system", label: "System users" },
  { key: "system-groups", label: "System groups" },
]

export const isGroupView = (v: AccountView) => v === "groups" || v === "system-groups"

const matches = (query: string, ...text: string[]) => text.join(" ").toLowerCase().includes(query.trim().toLowerCase())

export function usersOf(d: AccountsData, view: AccountView, query = ""): AccountUser[] {
  return d.users.filter((u) => (view === "system" ? isSystemUser(u) : !isSystemUser(u)) && matches(query, u.name, u.fullName, ...u.groups))
}

// Cortex's own account is of the machine, not a person, wherever its number
// falls.
export const isSystemUser = (u: AccountUser) => u.system || (u.protected !== "" && u.uid !== 0)

// Groups that give a person something (administrator, Cortex, Docker) sit with
// the ones people made, whatever their number.
export function groupsOf(d: AccountsData, view: AccountView, query = ""): AccountGroup[] {
  const own = (g: AccountGroup) => !g.system || g.note !== ""
  return d.groups.filter((g) => (view === "system-groups" ? !own(g) : own(g)) && matches(query, g.name, ...g.members, ...g.primary))
}

// choosableGroups are the ones a person can be put in, by hand: never their
// main one.
export const choosableGroups = (d: AccountsData, u?: AccountUser) =>
  d.groups.filter((g) => g.name !== u?.primaryGroup && g.name !== "root" && !(g.primary.length > 0 && g.members.length === 0 && g.name === g.primary[0] && g.name !== d.loginGroup))

// smbCandidates are the people who can be put in File Sharing.
export const smbCandidates = (d: AccountsData) => usersOf(d, "people").filter((u) => !u.samba && u.uid !== 0 && !u.protected)

export const SSH_LABEL: Record<SSHAccess, string> = { off: "No access", key: "Key only", password: "Password or key" }

export const PASSWORD_LABEL: Record<AccountUser["password"], string> = {
  set: "Set", locked: "Locked", none: "None", empty: "Empty: anyone gets in without one",
}

export const keyName = (k: SSHKey) => `${k.type.replace(/^ssh-|@openssh\.com$/g, "").toUpperCase()}${k.type === "ssh-rsa" ? ` ${k.bits}` : ""}`

// secondaryGroups is what the server takes as an account's groups: all but
// its main one.
export const secondaryGroups = (u: AccountUser) => u.groups.filter((g) => g !== u.primaryGroup)

export const toggled = (list: string[], item: string, on: boolean) => (on ? [...list.filter((x) => x !== item), item] : list.filter((x) => x !== item))

// MIN_PASSWORD mirrors the server's rule.
export const MIN_PASSWORD = 8

const MAX_KEY_FILE = 64 * 1024

// keyProblem says what is wrong with a text of public keys before it leaves
// the browser: a private key must never be sent. The server checks the rest.
export function keyProblem(text: string): string {
  if (/PRIVATE KEY|^PuTTY-User-Key-File/m.test(text)) return "That is a private key. It stays on your computer: choose the file ending in .pub."
  if (text.length > MAX_KEY_FILE) return "That file is too big to be a public key."
  if (text.trim() && !/^\s*(#|(ssh-|ecdsa-|sk-))/m.test(text)) return "That is not an SSH public key: it starts with ssh-ed25519, ssh-rsa or ecdsa-sha2."
  return ""
}

// readKeyFiles joins the chosen files, stopping at the first that is wrong.
export async function readKeyFiles(files: File[]): Promise<{ text: string; error: string }> {
  const parts: string[] = []
  for (const f of files) {
    const text = f.size > MAX_KEY_FILE ? "x".repeat(MAX_KEY_FILE + 1) : await f.text()
    const error = text.trim() ? keyProblem(text) : "That file is empty."
    if (error) return { text: "", error: `${f.name}: ${error}` }
    parts.push(text.trim())
  }
  return { text: parts.join("\n"), error: "" }
}
