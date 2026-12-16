import { useState, type ReactNode } from "react"

import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { CheckList } from "@/components/molecules/check-list"
import { KeyField } from "@/components/molecules/key-field"
import { PasswordField } from "@/components/molecules/password-field"
import { SettingRow } from "@/components/molecules/setting-row"
import { AccountForm } from "@/components/organisms/account-form"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import { choosableGroups, keyProblem, MIN_PASSWORD, secondaryGroups, SSH_LABEL, toggled, usersOf } from "@/lib/accounts"
import { addUserKeys, changeUser, createGroup, createUser, deleteUser, setGroupMembers, setUserPassword, setUserSamba } from "@/lib/api"
import type { AccountGroup, AccountsData, AccountUser, NewAccount, SSHAccess } from "@/lib/types"

type Props = { data: AccountsData; onData: (d: AccountsData) => void; onClose: () => void }
type UserProps = Props & { u: AccountUser }

const NAME = /^[a-z_][a-z0-9_-]{0,31}$/

const sshOptions = (Object.keys(SSH_LABEL) as SSHAccess[]).map((value) => ({ value, label: SSH_LABEL[value] }))

function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1 text-sm font-medium text-foreground">
      {label}
      {children}
      {hint && <span className="text-xs font-normal text-muted-foreground">{hint}</span>}
    </div>
  )
}

function NameField({ value, onChange, label, placeholder }: { value: string; onChange: (v: string) => void; label: string; placeholder: string }) {
  return (
    <Field label="Name" hint={value && !NAME.test(value) ? "Lowercase letters, digits, - and _, starting with a letter." : undefined}>
      <Input value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} maxLength={32} autoComplete="off" spellCheck={false}
        className="rounded-lg font-mono" aria-label={label} />
    </Field>
  )
}

const noLogin = (shell: string) => /\/(nologin|false)$/.test(shell)
const shellOptions = (shells: string[]) => shells.map((s) => ({ value: s, label: noLogin(s) ? "None (no terminal)" : s }))

export function UserCreateDialog({ data, onData, onClose }: Props) {
  const [u, setU] = useState<NewAccount>({
    name: "", fullName: "", shell: data.shells.find((s) => s.endsWith("/bash")) ?? data.shells[0], groups: [], password: "", ssh: "off", keys: "",
  })
  const set = (c: Partial<NewAccount>) => setU((p) => ({ ...p, ...c }))
  const has = (g: string) => u.groups.includes(g)
  const keys = u.ssh === "off" ? "" : u.keys
  const passwordOk = u.password === "" || u.password.length >= MIN_PASSWORD
  const needsPassword = u.password === "" && (has(data.loginGroup) || u.ssh === "password")
  return (
    <AccountForm title="New user" body="Makes a Linux account on this machine, with a home folder and a group of its own." button="Create user"
      ready={NAME.test(u.name) && passwordOk && !needsPassword && !keyProblem(keys)} save={() => createUser({ ...u, keys })} done={`User ${u.name} created`}
      onData={onData} onClose={onClose} testId="user-create">
      <div className="grid gap-3 sm:grid-cols-2">
        <NameField value={u.name} onChange={(name) => set({ name })} label="User name" placeholder="maria" />
        <Field label="Full name">
          <Input value={u.fullName} onChange={(e) => set({ fullName: e.target.value })} placeholder="optional" maxLength={100} className="rounded-lg" aria-label="Full name" />
        </Field>
      </div>
      <Field label="Password">
        <PasswordField value={u.password} onChange={(password) => set({ password })} label="Password" />
        <span className={needsPassword ? "text-xs font-normal text-warning" : "text-xs font-normal text-muted-foreground"}>
          {needsPassword ? "Signing in to Cortex, or over SSH with a password, needs one." : "Leave it empty for an account with no password: it enters only with an SSH key."}
        </span>
      </Field>
      <div className="flex flex-col gap-3 border-t border-line pt-3">
        {data.adminGroup && (
          <SettingRow label="Administrator" hint="Runs anything as root with sudo." htmlFor="new-admin">
            <ToggleSwitch id="new-admin" checked={has(data.adminGroup)} onChange={(v) => set({ groups: toggled(u.groups, data.adminGroup, v) })} />
          </SettingRow>
        )}
        <SettingRow label="Signs in to Cortex" hint="Whoever enters Cortex controls this whole machine." htmlFor="new-cortex">
          <ToggleSwitch id="new-cortex" checked={has(data.loginGroup)} onChange={(v) => set({ groups: toggled(u.groups, data.loginGroup, v) })} />
        </SettingRow>
        {data.ssh.installed && (
          <SettingRow label="SSH access" hint={noLogin(u.shell) ? "Needs a shell." : undefined}>
            <Select value={u.ssh} options={sshOptions} onChange={(ssh) => set({ ssh })} disabled={noLogin(u.shell)} aria-label="SSH access" className="w-44" />
          </SettingRow>
        )}
      </div>
      {u.ssh !== "off" && <Field label="SSH keys"><KeyField value={u.keys} onChange={(v) => set({ keys: v })} /></Field>}
      <Field label="Shell">
        <Select value={u.shell} options={shellOptions(data.shells)} onChange={(shell) => set({ shell, ...(noLogin(shell) ? { ssh: "off" as const } : {}) })} aria-label="Shell" />
      </Field>
    </AccountForm>
  )
}

export function UserEditDialog({ u, data, onData, onClose }: UserProps) {
  const [fullName, setFullName] = useState(u.fullName)
  const [shell, setShell] = useState(u.shell)
  const shells = data.shells.includes(u.shell) ? data.shells : [u.shell, ...data.shells]
  return (
    <AccountForm title={`Edit ${u.name}`} body="The user name itself stays: files and settings all over the machine point at it." button="Save"
      save={() => changeUser(u.name, { fullName, shell })} done={`${u.name} saved`} onData={onData} onClose={onClose} testId="user-edit">
      <Field label="Full name">
        <Input value={fullName} onChange={(e) => setFullName(e.target.value)} maxLength={100} className="rounded-lg" aria-label="Full name" />
      </Field>
      <Field label="Shell" hint={noLogin(shell) && u.ssh !== "off" ? "Without a shell it can no longer enter over SSH." : undefined}>
        <Select value={shell} options={shellOptions(shells)} onChange={setShell} aria-label="Shell" />
      </Field>
    </AccountForm>
  )
}

export function UserGroupsDialog({ u, data, onData, onClose }: UserProps) {
  const [groups, setGroups] = useState(() => secondaryGroups(u))
  const items = choosableGroups(data, u).map((g) => ({ name: g.name, note: g.note }))
  return (
    <AccountForm title={`Groups of ${u.name}`} body={<>Its main group, <span className="font-mono">{u.primaryGroup}</span>, always stays. Programs already running keep the old groups until {u.name} signs in again.</>}
      button="Save groups" save={() => changeUser(u.name, { groups })} done={`Groups of ${u.name} saved`} onData={onData} onClose={onClose} testId="user-groups">
      <CheckList items={items} value={groups} onChange={setGroups} label="Groups" />
    </AccountForm>
  )
}

export function PasswordDialog({ u, samba, onData, onClose }: UserProps & { samba?: boolean }) {
  const [password, setPassword] = useState("")
  return (
    <AccountForm title={samba ? `Samba password of ${u.name}` : `New password for ${u.name}`}
      body={samba ? "Used only to open the shared folders from Windows, macOS or a phone. It can be different from the account's own." :
        u.cortex ? `Every other Cortex session of ${u.name} ends. The Samba password, if any, does not change.` : "The Samba password, if any, does not change."}
      button="Set password" ready={password.length >= MIN_PASSWORD} save={() => (samba ? setUserSamba(u.name, password) : setUserPassword(u.name, password))}
      done={`${samba ? "Samba password" : "Password"} of ${u.name} set`} onData={onData} onClose={onClose} testId="user-password">
      <PasswordField value={password} onChange={setPassword} label="New password" />
    </AccountForm>
  )
}

export function KeysDialog({ u, onData, onClose }: UserProps) {
  const [keys, setKeys] = useState("")
  return (
    <AccountForm title={`Add an SSH key to ${u.name}`} body="The computer that has the matching private key enters without a password. Does what ssh-copy-id does."
      button="Add key" ready={keys.trim() !== "" && !keyProblem(keys)} save={() => addUserKeys(u.name, keys)} done={`Key added to ${u.name}`}
      onData={onData} onClose={onClose} testId="user-keys">
      <KeyField value={keys} onChange={setKeys} />
    </AccountForm>
  )
}

export function UserDeleteDialog({ u, onData, onClose }: UserProps) {
  const [home, setHome] = useState(false)
  return (
    <AccountForm title={`Remove ${u.name}?`} body="The account, its password, its SSH and Samba access and its place in every group go away. Files it owns elsewhere stay, with no owner."
      button={home ? "Remove user and files" : "Remove user"} danger save={() => deleteUser(u.name, home)} done={`User ${u.name} removed`} onData={onData} onClose={onClose} testId="user-delete">
      <SettingRow label="Delete its home folder too" hint={home ? `Everything in ${u.home} is lost. This cannot be undone.` : `${u.home} stays on the disk.`} htmlFor="del-home">
        <ToggleSwitch id="del-home" checked={home} onChange={setHome} />
      </SettingRow>
    </AccountForm>
  )
}

export function GroupCreateDialog({ data, onData, onClose }: Props) {
  const [name, setName] = useState("")
  const [members, setMembers] = useState<string[]>([])
  return (
    <AccountForm title="New group" body="People in one group can share folders and files given to it." button="Create group" ready={NAME.test(name)}
      save={() => createGroup({ name, members })} done={`Group ${name} created`} onData={onData} onClose={onClose} testId="group-create">
      <NameField value={name} onChange={setName} label="Group name" placeholder="photos" />
      <Field label="Members"><CheckList items={usersOf(data, "people").map((u) => ({ name: u.name, note: u.fullName }))} value={members} onChange={setMembers} label="Members" /></Field>
    </AccountForm>
  )
}

export function GroupMembersDialog({ g, data, onData, onClose }: Props & { g: AccountGroup }) {
  const [members, setMembers] = useState(g.members)
  const people = usersOf(data, "people").filter((u) => !g.primary.includes(u.name)).map((u) => ({ name: u.name, note: u.fullName }))
  const others = g.members.filter((m) => !people.some((p) => p.name === m)).map((name) => ({ name, locked: "A package's account: it stays." }))
  return (
    <AccountForm title={`Members of ${g.name}`} body={g.note || "Programs already running keep the old groups until their user signs in again."} button="Save members"
      save={() => setGroupMembers(g.name, members)} done={`Members of ${g.name} saved`} onData={onData} onClose={onClose} testId="group-members">
      <CheckList items={[...people, ...others]} value={members} onChange={setMembers} label="Members" />
    </AccountForm>
  )
}
