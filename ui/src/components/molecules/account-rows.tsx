import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { Button } from "@/components/ui/button"
import { SSH_LABEL } from "@/lib/accounts"
import { ChevronRightIcon, Icon, KeyIcon, LockIcon, ShieldIcon, TerminalIcon, UserIcon, UsersIcon } from "@/lib/icons"
import type { AccountGroup, AccountUser } from "@/lib/types"

export function UserMark({ u, size }: { u: AccountUser; size: "md" | "lg" }) {
  return <GlyphTile icon={UserIcon} hue={u.disabled || u.system ? "ink" : u.admin ? "purple" : "blue"} size={size} className={u.disabled ? "opacity-50" : undefined} />
}

export function GroupMark({ size }: { size: "md" | "lg" }) {
  return <GlyphTile icon={UsersIcon} hue="green" size={size} />
}

// UserRow is one account: who it is and what it may do. Its controls open
// with its record in the side sheet.
export function UserRow({ u, onOpen }: { u: AccountUser; onOpen: () => void }) {
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="user-row">
      <UserMark u={u} size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate font-mono text-sm font-medium text-foreground">{u.name}</span>
          {u.self && <Chip tone="brand">You</Chip>}
          {u.admin && <Chip icon={ShieldIcon} title="Runs anything as root">Administrator</Chip>}
          {u.cortex && <Chip title="Signs in to Cortex">Cortex</Chip>}
          {u.samba && <Chip title="Opens the shared folders over SMB">Samba</Chip>}
          {u.password === "empty" && <Chip tone="bad">Empty password</Chip>}
          {u.protected && <Chip icon={LockIcon} title={`Protected: ${u.protected}`}>Protected</Chip>}
        </div>
        <p className="truncate text-xs text-muted-foreground">{u.fullName && u.fullName !== u.name ? `${u.fullName} - ` : ""}{u.home}</p>
      </div>
      <Chip icon={u.ssh === "key" ? KeyIcon : TerminalIcon} tone={u.ssh === "off" ? "neutral" : "ok"} className="hidden md:inline-flex">SSH: {SSH_LABEL[u.ssh].toLowerCase()}</Chip>
      {u.disabled && <StatusBadge tone="idle" className="shrink-0" compact>Disabled</StatusBadge>}
      <Button variant="ghost" size="icon" onClick={onOpen} aria-label={`Show details of ${u.name}`} title="Rights, password, SSH, keys, groups">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}

export function GroupRow({ g, onOpen }: { g: AccountGroup; onOpen: () => void }) {
  const who = [...new Set([...g.primary, ...g.members])]
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="group-row">
      <GroupMark size="md" />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span className="truncate font-mono text-sm font-medium text-foreground">{g.name}</span>
          {g.protected && <Chip icon={LockIcon} title={`Cannot be removed: ${g.protected}`}>Protected</Chip>}
        </div>
        <p className="truncate text-xs text-muted-foreground">{who.length ? who.join(", ") : "nobody in it"}</p>
      </div>
      <Button variant="ghost" size="icon" onClick={onOpen} aria-label={`Show details of group ${g.name}`} title="Members">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
    </li>
  )
}
