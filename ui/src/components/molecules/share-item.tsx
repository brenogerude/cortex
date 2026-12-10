import { useState } from "react"

import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import { CameraIcon, ChevronRightIcon, EditIcon, EyeOffIcon, FolderSharedIcon, GlobalIcon, Icon, LockIcon, UserIcon } from "@/lib/icons"
import type { Share } from "@/lib/types"

// state is what a client gets when it opens the share.
function state(s: Share): { tone: "ok" | "bad" | "idle"; label: string } {
  if (!s.enabled) return { tone: "idle", label: "Off" }
  if (!s.pathOk) return { tone: "bad", label: "Folder missing" }
  return { tone: "ok", label: "Served" }
}

// snapshots says how the folder can be snapshotted: btrfs snapshots whole
// subvolumes, so a plain folder needs converting first.
export function snapshots(s: Share): { tone: "ok" | "neutral" | "warn"; label: string; title: string } {
  if (s.snapshotPolicy) return { tone: "ok", label: `Snapshots: ${s.snapshotPolicy}`, title: "A subvolume with a snapshot policy" }
  if (s.subvolume) return { tone: "neutral", label: "Subvolume, no snapshots", title: "Add a snapshot policy for this path under Snapshots" }
  return { tone: "warn", label: "Not a subvolume", title: "btrfs snapshots whole subvolumes; convert this folder under Snapshots to snapshot it" }
}

function who(s: Share): string {
  return s.validUsers.length ? s.validUsers.join(", ") : "All accounts"
}

// ShareItem is one SMB share: its name and folder, who may do what as chips,
// and a dangling folder inline with the folder found on a pool. The full
// record, Edit and Remove open in a side sheet; Remove sits alone at its
// bottom and only asks, the caller confirms.
export function ShareItem({ share: s, onEdit, onRemove }: { share: Share; onEdit: () => void; onRemove: () => void }) {
  const [open, setOpen] = useState(false)
  const st = state(s)
  const hue = st.tone === "ok" ? "blue" : st.tone === "bad" ? "orange" : "ink"
  const mark = <GlyphTile icon={FolderSharedIcon} hue={hue} size="lg" className={st.tone === "idle" ? "opacity-50" : undefined} />
  const then = (fn: () => void) => () => {
    setOpen(false)
    fn()
  }
  return (
    <article className="flex flex-col gap-3 well p-4" data-testid="share-row">
      <header className="flex items-start gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <p className="truncate text-[15px] leading-5 font-semibold text-foreground">{s.name}</p>
          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{s.path || "(no folder)"}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={st.tone} className="mr-1" compact>{st.label}</StatusBadge>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of ${s.name}`} title="Folder, access, settings, actions">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>

      <div className="flex flex-wrap gap-1.5" data-testid="share-chips">
        <Chip icon={s.readOnly ? LockIcon : undefined} tone={s.readOnly ? "neutral" : "ok"}>{s.readOnly ? "Read only" : "Read/write"}</Chip>
        <Chip icon={UserIcon}>{who(s)}</Chip>
        {s.guestOk && <Chip icon={GlobalIcon} tone="warn">Guests allowed</Chip>}
        {!s.browseable && <Chip icon={EyeOffIcon}>Hidden</Chip>}
        {s.pathOk && (() => {
          const sn = snapshots(s)
          return <Chip icon={CameraIcon} tone={sn.tone} title={sn.title} testId="share-snapshots">{sn.label}</Chip>
        })()}
        {s.custom.length > 0 && <Chip>{s.custom.length} custom setting{s.custom.length === 1 ? "" : "s"}</Chip>}
      </div>

      {s.comment && <p className="text-xs text-muted-foreground">{s.comment}</p>}

      {!s.pathOk && (
        <p className="rounded-lg bg-attention-soft p-2.5 text-xs text-danger" data-testid="path-problem">
          {s.pathProblem}{s.suggested ? ` - found at ${s.suggested}` : ""}
        </p>
      )}

      {open && (
        <DetailSheet
          title={s.name}
          subtitle={s.path || "no folder"}
          mark={mark}
          badge={<StatusBadge tone={st.tone}>{st.label}</StatusBadge>}
          onClose={() => setOpen(false)}
          testId="share-details"
        >
          <div className="flex flex-wrap gap-2" data-testid="share-actions">
            <Button variant="outline" size="sm" className="rounded-lg" onClick={then(onEdit)} aria-label={`Edit ${s.name}`}>
              <Icon icon={EditIcon} size={14} /> Edit
            </Button>
          </div>
          <DetailSection title="Folder">
            <DetailList>
              <DetailRow k="Path" v={s.path || "none"} />
              <DetailRow k="State" v={s.pathOk ? "present" : s.pathProblem} kind="text" />
              <DetailRow k="Found at" v={s.suggested} />
              {s.pathOk && <DetailRow k="Subvolume" v={s.subvolume ? "yes" : "no, a plain folder"} kind="text" />}
              {s.pathOk && <DetailRow k="Snapshots" v={s.snapshotPolicy || "no policy"} kind="text" />}
              <DetailRow k="Comment" v={s.comment} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Access">
            <DetailList>
              <DetailRow k="SMB" v={s.enabled ? "served" : "off"} kind="text" />
              <DetailRow k="Mode" v={s.readOnly ? "read only" : "read/write"} kind="text" />
              <DetailRow k="Accounts" v={who(s)} kind="text" />
              <DetailRow k="Guests" v={s.guestOk ? "allowed" : "no"} kind="text" />
              <DetailRow k="Browseable" v={s.browseable ? "yes" : "hidden from the share list"} kind="text" />
            </DetailList>
          </DetailSection>
          {s.custom.length > 0 && (
            <DetailSection title="Custom settings">
              <DetailList>
                {s.custom.map((p) => <DetailRow key={p.key} k={p.key} v={p.value} />)}
              </DetailList>
            </DetailSection>
          )}
          <DangerZone actions={[{ label: "Remove share", aria: `Remove ${s.name}`, onClick: then(onRemove) }]} testId="share-danger">
            Removing the share drops it from smb.conf, so clients can no longer open it. The folder and every file in it stay where they are.
          </DangerZone>
        </DetailSheet>
      )}
    </article>
  )
}
