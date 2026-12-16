import type { ReactNode } from "react"

import { Chip } from "@/components/atoms/chip"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { GroupMark, UserMark } from "@/components/molecules/account-rows"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet, type DangerAction } from "@/components/molecules/detail-sheet"
import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import { Select } from "@/components/ui/select"
import { keyName, PASSWORD_LABEL, SSH_LABEL } from "@/lib/accounts"
import { DeleteIcon, Icon, KeyIcon, PowerIcon } from "@/lib/icons"
import type { AccountGroup, AccountsData, AccountUser, SSHAccess, SSHKey } from "@/lib/types"

// UserAsk is what a control of the sheet asks for; the page opens the dialog
// or runs it.
export type UserAsk =
  | { kind: "edit" | "groups" | "password" | "samba" | "samba-off" | "keys" | "delete" | "lock" | "unlock" | "disable" | "enable" }
  | { kind: "admin" | "cortex" | "nopasswd"; on: boolean }
  | { kind: "ssh"; access: SSHAccess }
  | { kind: "key-off"; key: SSHKey }

function Note({ children }: { children: ReactNode }) {
  return <p className="text-xs text-muted-foreground">{children}</p>
}

// UserSheet is one account's record and every control over it. Root keeps its
// rights; a package's account is shown only.
export function UserSheet({ u, data, locked, onAsk, onClose }: { u: AccountUser; data: AccountsData; locked: boolean; onAsk: (a: UserAsk) => void; onClose: () => void }) {
  const fixed = u.protected !== ""
  const root = u.uid === 0
  const ssh = data.ssh
  const noShell = /\/(nologin|false)$/.test(u.shell)
  const danger: DangerAction[] = fixed || root || u.self ? [] : [
    ...(u.disabled ? [] : [{ label: "Disable account", aria: `Disable ${u.name}`, icon: PowerIcon, onClick: () => onAsk({ kind: "disable" }), disabled: locked }]),
    { label: "Remove user", aria: `Remove ${u.name}`, onClick: () => onAsk({ kind: "delete" }), disabled: locked },
  ]
  return (
    <DetailSheet title={u.name} subtitle={u.fullName || u.home} mark={<UserMark u={u} size="lg" />} onClose={onClose} testId="user-details"
      badge={<StatusBadge tone={u.disabled ? "idle" : "ok"}>{u.disabled ? "Disabled" : "Active"}</StatusBadge>}>
      {fixed && <p className="rounded-lg bg-muted p-3 text-xs text-muted-foreground">Shown only: {u.protected}.</p>}
      {!fixed && !root && (
        <div className="flex flex-wrap gap-2">
          {u.disabled && <Button size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "enable" })}>Enable account</Button>}
          <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "edit" })}>Edit name and shell</Button>
        </div>
      )}
      <DetailSection title="Account">
        <DetailList>
          <DetailRow k="User number" v={u.uid} kind="num" />
          <DetailRow k="Home folder" v={u.home} />
          <DetailRow k="Shell" v={u.shell} />
          <DetailRow k="Password" v={PASSWORD_LABEL[u.password]} kind="text" className={u.password === "empty" ? "text-danger" : undefined} />
        </DetailList>
      </DetailSection>

      {!fixed && (
        <>
          <DetailSection title="Password">
            <div className="flex flex-wrap gap-2">
              <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "password" })}>
                {u.password === "none" ? "Set a password" : "Change password"}
              </Button>
              {u.password === "locked" && <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "unlock" })}>Unlock</Button>}
              {(u.password === "set" || u.password === "empty") && !u.self && (
                <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "lock" })}>Lock</Button>
              )}
            </div>
            <Note>A locked password is kept but refused. SSH keys keep working.</Note>
          </DetailSection>

          <DetailSection title="Rights">
            {root ? <Note>root can do everything on this machine. It never signs in to Cortex.</Note> : (
              <div className="flex flex-col gap-3 well px-3.5 py-3">
                {data.adminGroup && (
                  <SettingRow label="Administrator" hint={u.admin && !u.groups.includes(data.adminGroup) ? "Given by a sudoers file, not by the group." : "Runs anything as root with sudo."}>
                    <ToggleSwitch checked={u.admin} disabled={locked || (u.admin && !u.groups.includes(data.adminGroup))} aria-label="Administrator" onChange={(on) => onAsk({ kind: "admin", on })} />
                  </SettingRow>
                )}
                {u.admin && (
                  <SettingRow label="sudo without a password" hint="Handy for scripts; whoever gets into the account is root at once.">
                    <ToggleSwitch checked={u.sudoNoPassword} disabled={locked} aria-label="sudo without a password" onChange={(on) => onAsk({ kind: "nopasswd", on })} />
                  </SettingRow>
                )}
                <SettingRow label="Signs in to Cortex" hint={u.groups.includes(data.loginGroup) && !u.cortex ? "Allowed, but it needs a working password and an active account." : "Whoever enters Cortex controls this whole machine."}>
                  <ToggleSwitch checked={u.groups.includes(data.loginGroup)} disabled={locked || u.self} aria-label="Signs in to Cortex" onChange={(on) => onAsk({ kind: "cortex", on })} />
                </SettingRow>
              </div>
            )}
          </DetailSection>

          {ssh.installed && (
            <DetailSection title="SSH">
              <div className="flex flex-col gap-3 well px-3.5 py-3">
                <SettingRow label="Access" hint={noShell ? "Needs a shell: edit the account first." : u.ssh === "key" && u.keys.length === 0 ? "No key yet, so it cannot enter." : undefined}>
                  <Select value={u.ssh} options={(Object.keys(SSH_LABEL) as SSHAccess[]).map((value) => ({ value, label: SSH_LABEL[value] }))}
                    disabled={locked || noShell || ssh.foreign !== ""} onChange={(access) => onAsk({ kind: "ssh", access })} aria-label="SSH access" className="w-44" />
                </SettingRow>
                {ssh.foreign && <p className="text-xs text-warning">{ssh.foreign}.</p>}
              </div>
              {u.keysError ? <p className="text-xs text-warning">{u.keysError}</p> : u.keys.length > 0 && (
                <ul className="divide-y divide-line well p-0">
                  {u.keys.map((k) => (
                    <li key={k.fingerprint} className="flex items-center gap-3 px-3 py-2" data-testid="key-row">
                      <Icon icon={KeyIcon} size={14} className="shrink-0 text-muted-foreground" />
                      <div className="min-w-0 flex-1">
                        <p className="flex flex-wrap items-center gap-1.5 text-sm font-medium text-foreground">
                          <span className="truncate">{k.comment || "no name"}</span>
                          <Chip>{keyName(k)}</Chip>
                          {k.restricted && <Chip title="Its line has options, such as a forced command">Restricted</Chip>}
                        </p>
                        <p className="truncate font-mono text-xs text-muted-foreground" title={k.fingerprint}>{k.fingerprint}</p>
                      </div>
                      <Button variant="ghost" size="icon" disabled={locked} onClick={() => onAsk({ kind: "key-off", key: k })} aria-label={`Remove key ${k.comment || k.fingerprint}`}>
                        <Icon icon={DeleteIcon} size={14} />
                      </Button>
                    </li>
                  ))}
                </ul>
              )}
              {!u.keysError && (
                <div><Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "keys" })}><Icon icon={KeyIcon} size={14} /> Add a key</Button></div>
              )}
            </DetailSection>
          )}

          {data.samba && !root && (
            <DetailSection title="Samba">
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "samba" })}>{u.samba ? "Change Samba password" : "Give Samba access"}</Button>
                {u.samba && <Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "samba-off" })}>Take it away</Button>}
              </div>
              <Note>Opens the shared folders over SMB, with a password of its own. Which folders, and how, is set in Shared Folders.</Note>
            </DetailSection>
          )}
        </>
      )}

      <DetailSection title="Groups">
        <div className="flex flex-wrap items-center gap-1.5">
          {u.groups.map((g) => <Chip key={g} mono title={g === u.primaryGroup ? "Its main group" : undefined}>{g}</Chip>)}
        </div>
        {!fixed && !root && <div><Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={() => onAsk({ kind: "groups" })}>Change groups</Button></div>}
      </DetailSection>
      {u.self && <Note>You are signed in with this account, so it cannot be disabled or removed from here.</Note>}
      <DangerZone actions={danger} testId="user-danger">A disabled account keeps its files and settings but cannot enter anywhere. Removing it is for good.</DangerZone>
    </DetailSheet>
  )
}

export function GroupSheet({ g, locked, onMembers, onDelete, onClose }: { g: AccountGroup; locked: boolean; onMembers: () => void; onDelete: () => void; onClose: () => void }) {
  return (
    <DetailSheet title={g.name} subtitle={`Group number ${g.gid}`} mark={<GroupMark size="lg" />} onClose={onClose} testId="group-details">
      {g.note && <p className="rounded-lg bg-warning/5 p-3 text-xs text-warning ring-1 ring-warning/25">{g.note}</p>}
      <DetailSection title="Members">
        <DetailList>
          <DetailRow k="Added to it" v={g.members.join(", ") || "nobody"} />
          <DetailRow k="Main group of" v={g.primary.join(", ")} />
        </DetailList>
        <div><Button variant="outline" size="sm" className="rounded-lg" disabled={locked} onClick={onMembers}>Change members</Button></div>
      </DetailSection>
      {g.protected ? <Note>It cannot be removed: {g.protected}.</Note> : (
        <DangerZone actions={[{ label: "Remove group", aria: `Remove group ${g.name}`, onClick: onDelete, disabled: locked }]}>
          Files given to the group stay, with no group name.
        </DangerZone>
      )}
    </DetailSheet>
  )
}
