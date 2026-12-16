import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { GroupRow, UserRow } from "@/components/molecules/account-rows"
import { ActionButton } from "@/components/molecules/action-button"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import {
  GroupCreateDialog, GroupMembersDialog, KeysDialog, PasswordDialog, UserCreateDialog, UserDeleteDialog, UserEditDialog, UserGroupsDialog,
} from "@/components/organisms/account-dialogs"
import { AccountForm } from "@/components/organisms/account-form"
import { GroupSheet, UserSheet, type UserAsk } from "@/components/organisms/account-sheets"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { ACCOUNT_VIEWS, groupsOf, isGroupView, secondaryGroups, SSH_LABEL, toggled, usersOf, type AccountView } from "@/lib/accounts"
import {
  AccountsError, changeUser, confirmSSH, deleteGroup, getAccounts, lockUserPassword, removeUserKey, removeUserSamba, revertSSH, setUserSSH,
} from "@/lib/api"
import { secondsLeft } from "@/lib/gateway"
import { paginate } from "@/lib/health"
import { Icon, LoadingIcon, PlusIcon, RefreshIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { AccountsData, AccountUser, SSHAccess } from "@/lib/types"

const PAGE_SIZE = 10

type Asked = { on: "user"; name: string; ask: UserAsk } | { on: "group"; name: string; kind: "members" | "delete" } | { on: "new"; kind: "user" | "group" }

type Confirm = { title: string; body: string; button: string; danger?: boolean; done: string; save: () => Promise<AccountsData> }

const RANK: Record<SSHAccess, number> = { off: 0, key: 1, password: 2 }

// confirmOf words the changes that only need a yes. The others have a dialog
// of their own.
function confirmOf(u: AccountUser, a: UserAsk, d: AccountsData): Confirm | null {
  const n = u.name
  const groups = (g: string, on: boolean) => changeUser(n, { groups: toggled(secondaryGroups(u), g, on) })
  switch (a.kind) {
    case "admin":
      return a.on
        ? { title: `Make ${n} an administrator?`, body: `It joins the ${d.adminGroup} group and can do anything on this machine as root.`, button: "Make administrator", done: `${n} is an administrator`, save: () => groups(d.adminGroup, true) }
        : { title: `Stop ${n} from being an administrator?`, body: `It leaves the ${d.adminGroup} group and can no longer use sudo.`, button: "Remove administrator", danger: true, done: `${n} is no longer an administrator`, save: () => groups(d.adminGroup, false) }
    case "cortex":
      return a.on
        ? { title: `Let ${n} sign in to Cortex?`, body: "Cortex has no limited users: whoever enters controls the disks, the network and every account of this machine.", button: "Allow", done: `${n} can sign in to Cortex`, save: () => groups(d.loginGroup, true) }
        : { title: `Stop ${n} from signing in to Cortex?`, body: "Its open Cortex sessions end now.", button: "Stop", danger: true, done: `${n} no longer signs in to Cortex`, save: () => groups(d.loginGroup, false) }
    case "nopasswd":
      return a.on
        ? { title: `Let ${n} use sudo without a password?`, body: "Anyone who gets into the account, with its SSH key for example, is root at once.", button: "Allow", danger: true, done: `${n} uses sudo without a password`, save: () => changeUser(n, { sudoNoPassword: true }) }
        : { title: `Ask ${n} for a password on sudo?`, body: u.password === "set" ? "Scripts that use sudo with this account will stop at the question." : "The account has no working password, so it will not be able to use sudo until it gets one.", button: "Ask for it", done: `sudo asks ${n} for a password`, save: () => changeUser(n, { sudoNoPassword: false }) }
    case "ssh": {
      const first = d.ssh.managed ? "" : " From now on only the accounts allowed here enter over SSH; everyone who can enter today stays allowed."
      const less = RANK[a.access] < RANK[u.ssh]
      const noKey = a.access === "key" && u.keys.length === 0 ? ` ${n} has no key yet, so it could not enter at all: add one first.` : ""
      return {
        title: `SSH for ${n}: ${SSH_LABEL[a.access].toLowerCase()}?`, button: "Apply", danger: less, done: `SSH for ${n}: ${SSH_LABEL[a.access].toLowerCase()}`,
        body: `${less ? "You then have 90 seconds to keep the change; otherwise it goes back by itself. Sessions already open stay." : "It applies at once."}${noKey}${first}`,
        save: () => setUserSSH(n, a.access),
      }
    }
    case "key-off": {
      const last = u.keys.length === 1
      return {
        title: `Remove the key ${a.key.comment || a.key.fingerprint}?`, button: "Remove key", danger: true, done: "Key removed",
        body: `The computer that uses it can no longer enter as ${n}.${last ? (u.ssh === "key" ? ` It is the last key, and ${n} enters only with a key: nobody will enter as it over SSH.` : " It is the last key.") : ""} This one does not go back by itself.`,
        save: () => removeUserKey(n, a.key.fingerprint),
      }
    }
    case "lock":
      return { title: `Lock the password of ${n}?`, body: `It is refused everywhere until you unlock it${u.cortex ? ", and its Cortex sessions end" : ""}. SSH keys keep working.`, button: "Lock", danger: true, done: `Password of ${n} locked`, save: () => lockUserPassword(n, true) }
    case "unlock":
      return { title: `Unlock the password of ${n}?`, body: "The old password works again.", button: "Unlock", done: `Password of ${n} unlocked`, save: () => lockUserPassword(n, false) }
    case "disable":
      return { title: `Disable ${n}?`, body: "It can no longer enter: not here, not over SSH, not on the shared folders. Its files stay, and you can enable it again.", button: "Disable", danger: true, done: `${n} disabled`, save: () => changeUser(n, { disabled: true }) }
    case "enable":
      return { title: `Enable ${n}?`, body: "It enters again with the password, keys and rights it had.", button: "Enable", done: `${n} enabled`, save: () => changeUser(n, { disabled: false }) }
    case "samba-off":
      return { title: `Take Samba access from ${n}?`, body: "It can no longer open the shared folders over SMB. The account itself does not change.", button: "Take away", danger: true, done: `${n} has no Samba access`, save: () => removeUserSamba(n) }
  }
  return null
}

function Summary({ d }: { d: AccountsData }) {
  const people = usersOf(d, "people")
  const n = (f: (u: AccountUser) => boolean) => String(people.filter(f).length)
  return (
    <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="accounts-summary">
      <FigureStrip>
        <Figure label="Users" value={String(people.length)} sub="root included" />
        <Figure label="Administrators" value={n((u) => u.admin)} sub="can become root" />
        <Figure label="Enter over SSH" value={n((u) => u.ssh !== "off" && !u.disabled)} sub={d.ssh.installed ? (d.ssh.managed ? "chosen here" : "no list yet") : "no SSH server"} />
        <Figure label="Sign in to Cortex" value={n((u) => u.cortex)} sub="control everything" />
      </FigureStrip>
    </div>
  )
}

// AccountsPage manages the Linux accounts and groups of the selected machine.
// A row opens its record, where every control lives; each change asks first.
export function AccountsPage() {
  const [data, setData] = useState<AccountsData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [query, setQuery] = useState("")
  const [page, setPage] = useState(0)
  const [view, setView] = useState<AccountView>("people")
  const [open, setOpen] = useState<{ on: "user" | "group"; name: string } | null>(null)
  const [asked, setAsked] = useState<Asked | null>(null)
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(() => Date.now())

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setData(await getAccounts())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load])

  const pending = data?.ssh.pending
  const left = pending ? secondsLeft(pending.deadline, now) : 0
  useEffect(() => {
    if (!pending) return
    setNow(Date.now())
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [pending])
  useEffect(() => {
    if (!pending || left > 0) return
    const t = setTimeout(() => void load(), 1500)
    return () => clearTimeout(t)
  }, [pending, left, load])

  async function settle(fn: () => Promise<AccountsData>, ok: string) {
    setBusy(true)
    try {
      setData(await fn())
      toast.success(ok)
    } catch (e) {
      if (e instanceof AccountsError && e.data) setData(e.data)
      toast.error("Could not do it", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const go = (v: AccountView) => {
    setView(v)
    setPage(0)
  }
  const groups = isGroupView(view)
  const locked = busy || !!pending
  const users = data ? paginate(groups ? [] : usersOf(data, view, query), page, PAGE_SIZE) : null
  const sets = data ? paginate(groups ? groupsOf(data, view, query) : [], page, PAGE_SIZE) : null
  const total = data ? (groups ? groupsOf(data, view, query) : usersOf(data, view, query)).length : 0
  const user = open?.on === "user" ? data?.users.find((u) => u.name === open.name) : undefined
  const group = open?.on === "group" ? data?.groups.find((g) => g.name === open.name) : undefined

  function dialog() {
    if (!data || !asked) return null
    const p = { data, onData: setData, onClose: () => setAsked(null) }
    if (asked.on === "new") return asked.kind === "user" ? <UserCreateDialog {...p} /> : <GroupCreateDialog {...p} />
    if (asked.on === "group") {
      const g = data.groups.find((x) => x.name === asked.name)
      if (!g) return null
      if (asked.kind === "members") return <GroupMembersDialog {...p} g={g} />
      return <AccountForm {...p} title={`Remove the group ${g.name}?`} body="Its members lose what it gave them. Files given to it stay, with no group name." button="Remove group" danger
        save={() => deleteGroup(g.name)} done={`Group ${g.name} removed`} testId="account-confirm" />
    }
    const u = data.users.find((x) => x.name === asked.name)
    if (!u) return null
    switch (asked.ask.kind) {
      case "edit": return <UserEditDialog {...p} u={u} />
      case "groups": return <UserGroupsDialog {...p} u={u} />
      case "password": return <PasswordDialog {...p} u={u} />
      case "samba": return <PasswordDialog {...p} u={u} samba />
      case "keys": return <KeysDialog {...p} u={u} />
      case "delete": return <UserDeleteDialog {...p} u={u} />
    }
    const c = confirmOf(u, asked.ask, data)
    return c && <AccountForm {...p} {...c} testId="account-confirm" />
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <ActionButton icon={RefreshIcon} label="Refresh" aria-label="Refresh users" onClick={load} disabled={loading} spin={loading} />
        <ActionButton primary icon={PlusIcon} label={groups ? "New group" : "New user"} onClick={() => setAsked({ on: "new", kind: groups ? "group" : "user" })} disabled={!data || locked} />
      </HeaderActions>

      {pending && (
        <Panel className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="pending-banner" role="status">
          <div className="min-w-0 flex-1 basis-60">
            <p className="text-sm font-medium text-foreground">Applied: {pending.summary}</p>
            <p className="text-xs text-muted-foreground">
              Reverting in <span className="num">{left}</span>s unless you keep it. Try to enter over SSH from another window first; if it fails, just wait.
            </p>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => settle(revertSSH, "Change reverted")}>Revert now</Button>
            <Button className="rounded-lg" disabled={busy} onClick={() => settle(confirmSSH, "Change kept")}>Keep</Button>
          </div>
        </Panel>
      )}

      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Input aria-label="Search users and groups" placeholder="Search by name or group" value={query} className="rounded-lg sm:max-w-xs"
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(0)
          }} />
        <div className="no-scrollbar -mx-4 flex gap-1 overflow-x-auto px-4 sm:mx-0 sm:flex-wrap sm:overflow-visible sm:px-0" role="group" aria-label="Show">
          {ACCOUNT_VIEWS.map((v) => (
            <Button key={v.key} size="sm" variant={view === v.key ? "secondary" : "ghost"} className="shrink-0 rounded-lg" aria-pressed={view === v.key} onClick={() => go(v.key)}>
              {v.label}
              {data && <span className="num text-2xs text-muted-foreground">{(isGroupView(v.key) ? groupsOf(data, v.key) : usersOf(data, v.key)).length}</span>}
            </Button>
          ))}
        </div>
      </div>

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load the users: {error}</Panel>
      ) : !data || !users || !sets ? (
        <Panel className="flex items-center justify-center text-muted-foreground"><Icon icon={LoadingIcon} size={22} className="animate-spin" /></Panel>
      ) : (
        <Panel className="flex flex-col gap-4">
          <Summary d={data} />
          {total === 0 ? (
            <p className="py-6 text-center text-sm text-muted-foreground">Nothing matches.</p>
          ) : (
            <ul className="divide-y divide-line well p-0">
              {users.rows.map((u) => <UserRow key={u.name} u={u} onOpen={() => setOpen({ on: "user", name: u.name })} />)}
              {sets.rows.map((g) => <GroupRow key={g.name} g={g} onOpen={() => setOpen({ on: "group", name: g.name })} />)}
            </ul>
          )}
          <Pager view={groups ? sets : users} total={total} onPage={setPage} testId="accounts-pager" />
        </Panel>
      )}

      {user && data && <UserSheet u={user} data={data} locked={locked} onAsk={(ask) => setAsked({ on: "user", name: user.name, ask })} onClose={() => setOpen(null)} />}
      {group && (
        <GroupSheet g={group} locked={locked} onMembers={() => setAsked({ on: "group", name: group.name, kind: "members" })}
          onDelete={() => setAsked({ on: "group", name: group.name, kind: "delete" })} onClose={() => setOpen(null)} />
      )}
      {dialog()}
    </div>
  )
}
