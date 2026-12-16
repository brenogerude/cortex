import { useCallback, useEffect, useState } from "react"
import { Link } from "react-router-dom"

import { Chip } from "@/components/atoms/chip"
import { Panel } from "@/components/atoms/panel"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { UserMark } from "@/components/molecules/account-rows"
import { ActionButton } from "@/components/molecules/action-button"
import { PasswordField } from "@/components/molecules/password-field"
import { SettingRow } from "@/components/molecules/setting-row"
import { AccountForm } from "@/components/organisms/account-form"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/select"
import { MIN_PASSWORD, smbCandidates } from "@/lib/accounts"
import { addSmbUser, getAccounts, removeSmbUser } from "@/lib/api"
import { PlusIcon } from "@/lib/icons"
import type { AccountsData, AccountUser } from "@/lib/types"

type Asked = { kind: "add" } | { kind: "sync" | "remove"; u: AccountUser }
type DialogProps = { onData: (d: AccountsData) => void; onClose: () => void }

// SmbUsers lists who opens the shared folders: the machine's own accounts,
// each with its own password. reload changes when the page reads again.
export function SmbUsers({ reload }: { reload: number }) {
  const [data, setData] = useState<AccountsData | null>(null)
  const [error, setError] = useState("")
  const [asked, setAsked] = useState<Asked | null>(null)

  const load = useCallback(async () => {
    try {
      setData(await getAccounts())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }, [])
  useEffect(() => {
    void load()
  }, [load, reload])

  const users = data?.users.filter((u) => u.samba) ?? []
  const people = data ? smbCandidates(data) : []
  const p = { onData: setData, onClose: () => setAsked(null) }
  return (
    <Panel className="flex flex-col gap-3" aria-label="Users" data-testid="smb-users">
      <header className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <h3 className="text-sm font-medium text-foreground">Users</h3>
          <p className="text-xs text-muted-foreground">They open the shared folders with their own password on this machine. Which folders, and how, is set in Shared Folders.</p>
        </div>
        <ActionButton icon={PlusIcon} label="Add user" onClick={() => setAsked({ kind: "add" })} disabled={people.length === 0} />
      </header>
      {error && (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-sm text-danger" role="alert">Could not read the users: {error}</p>
          <Button variant="outline" size="sm" onClick={load}>Try again</Button>
        </div>
      )}
      {data && users.length === 0 && <p className="well p-4 text-center text-sm text-muted-foreground">Nobody yet. Only the folders open to guests can be reached.</p>}
      {users.length > 0 && (
        <ul className="divide-y divide-line well p-0">
          {users.map((u) => (
            <li key={u.name} className="flex flex-wrap items-center gap-3 px-3 py-2.5" data-testid="smb-user-row">
              <UserMark u={u} size="md" />
              <div className="min-w-0 flex-1 basis-48">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <span className="truncate font-mono text-sm font-medium text-foreground">{u.name}</span>
                  {u.disabled ? <Chip>Disabled</Chip> : u.password === "locked" ? <Chip tone="warn">Password locked</Chip> : u.sambaStale && <Chip tone="warn">Password may differ</Chip>}
                </div>
                <p className="text-xs text-muted-foreground">
                  {u.sambaStale ? "Cortex did not set this password, so File Sharing may take another one. Sync it, or change it in Users and Groups." : u.fullName || u.home}
                </p>
              </div>
              <div className="flex shrink-0 gap-2">
                {u.sambaStale && <Button variant="outline" size="sm" className="rounded-lg" onClick={() => setAsked({ kind: "sync", u })} aria-label={`Sync the password of ${u.name}`}>Sync</Button>}
                <Button variant="outline" size="sm" className="rounded-lg" onClick={() => setAsked({ kind: "remove", u })} aria-label={`Remove ${u.name} from File Sharing`}>Remove</Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      {data && people.length === 0 && (
        <p className="text-xs text-muted-foreground">
          Every user of this machine is already here. Make more in <Link to={{ pathname: "/control-panel/users", search: window.location.search }} className="rounded-md font-medium text-brand outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">Users and Groups</Link>.
        </p>
      )}

      {asked?.kind === "add" && <AccessDialog {...p} people={people} />}
      {asked?.kind === "sync" && <AccessDialog {...p} people={[asked.u]} sync />}
      {asked?.kind === "remove" && (
        <AccountForm {...p} title={`Remove ${asked.u.name} from File Sharing?`} body="It can no longer open the shared folders. The account, its password and its files stay as they are." button="Remove" danger
          save={() => removeSmbUser(asked.u.name)} done={`${asked.u.name} removed from File Sharing`} testId="smb-user-remove" />
      )}
    </Panel>
  )
}

// AccessDialog asks for the account's password once: Linux keeps only a hash
// of it, and Samba needs one of another kind. An account with no working
// password gets a new one.
function AccessDialog({ people, sync, onData, onClose }: DialogProps & { people: AccountUser[]; sync?: boolean }) {
  const [name, setName] = useState(people[0].name)
  const [password, setPassword] = useState("")
  const [asNew, setAsNew] = useState(false)
  const u = people.find((x) => x.name === name) ?? people[0]
  const must = u.password !== "set"
  const isNew = must || asNew
  return (
    <AccountForm title={sync ? `Sync the password of ${u.name}` : "Add a user to File Sharing"} button={sync ? "Sync password" : "Add user"}
      body="One password for everything: when it changes in Users and Groups, it changes here too."
      ready={isNew ? password.length >= MIN_PASSWORD : password !== ""} save={() => addSmbUser(u.name, password, isNew)}
      done={sync ? `Password of ${u.name} synced` : `${u.name} added to File Sharing`} onData={onData} onClose={onClose} testId="smb-user-add">
      {!sync && (
        <SettingRow label="User" hint="An account of this machine.">
          <Select value={u.name} options={people.map((x) => ({ value: x.name, label: x.fullName && x.fullName !== x.name ? `${x.name} (${x.fullName})` : x.name }))}
            onChange={(v) => { setName(v); setPassword("") }} aria-label="User" className="w-full sm:w-56" />
        </SettingRow>
      )}
      {!must && (
        <SettingRow label="Give it a new password" hint="For when you do not know the current one." htmlFor="smb-new-password">
          <ToggleSwitch id="smb-new-password" checked={asNew} onChange={(v) => { setAsNew(v); setPassword("") }} />
        </SettingRow>
      )}
      <div className="flex flex-col gap-1 text-sm font-medium text-foreground">
        {isNew ? `New password of ${u.name}` : `Current password of ${u.name}`}
        <PasswordField value={password} onChange={setPassword} label="Password" current={!isNew} />
        <span className="text-xs font-normal text-muted-foreground">
          {isNew
            ? `${must ? `${u.name} has no working password. ` : ""}It becomes the password of the account everywhere: this machine, SSH${u.cortex ? ", Cortex" : ""} and the shared folders.`
            : "The one it already uses on this machine. The system does not let anyone read it, so type it this once."}
        </span>
      </div>
    </AccountForm>
  )
}
