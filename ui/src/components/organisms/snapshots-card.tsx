import { useCallback, useEffect, useState } from "react"

import { AddButton } from "@/components/atoms/add-button"
import { Chip } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import { CardShell } from "@/components/molecules/card-shell"
import { SnapshotItem } from "@/components/molecules/snapshot-item"
import { SnapshotBrowser } from "@/components/organisms/snapshot-browser"
import { DeletePolicyDialog, SnapshotPolicySheet } from "@/components/organisms/snapshot-policy-sheet"
import { Button } from "@/components/ui/button"
import { snapshotPolicies } from "@/lib/api"
import { CameraIcon, ChevronRightIcon, Icon } from "@/lib/icons"
import { newPolicy, policyOfSnapshot, policyState, scheduleText } from "@/lib/snapshots"
import type { CardSlot, SnapshotPolicies, SnapshotPolicy, SnapshotsData } from "@/lib/types"

// Snapshots can be numerous; show the newest handful and note the remainder.
const VISIBLE = 6

// SnapshotsCard holds the snapshot policies (what is snapshotted, how often,
// how many are kept) and the snapshots on the pools. Each policy opens its
// editor in a side sheet; "New policy" opens an empty one.
export function SnapshotsCard({ slot }: { slot?: CardSlot }) {
  const data = slot?.data as SnapshotsData | undefined
  const snapshots = data?.snapshots ?? []
  const count = data?.count ?? snapshots.length
  const [cfg, setCfg] = useState<SnapshotPolicies | null>(null)
  const [editing, setEditing] = useState<SnapshotPolicy | null>(null)
  const [deleting, setDeleting] = useState<SnapshotPolicy | null>(null)
  const [loadError, setLoadError] = useState("")
  const [browsing, setBrowsing] = useState("")
  const [all, setAll] = useState(false)

  const load = useCallback(() => {
    snapshotPolicies()
      .then((r) => {
        setCfg(r)
        setLoadError("")
      })
      .catch((e) => {
        setCfg(null)
        setLoadError(e instanceof Error ? e.message : String(e))
      })
  }, [])
  // Reload when the snapshot list changes: a run updates counts and next runs.
  useEffect(load, [load, count])

  const policies = cfg?.policies ?? []
  const roots = cfg?.roots ?? []
  // Newest first: snapshot folders are named by time, so the path sorts them.
  const sorted = [...snapshots].sort((a, b) => b.path.localeCompare(a.path))
  const shown = all ? sorted : sorted.slice(0, VISIBLE)
  const hidden = Math.max(0, count - shown.length)
  const blocked = policies.filter((p) => p.missing || !p.subvolume).length
  const add = () => setEditing(newPolicy(roots[0]?.path ?? ""))

  return (
    <CardShell
      title="Snapshots"
      subtitle={`${policies.length} ${policies.length === 1 ? "policy" : "policies"} - ${count} snapshot${count === 1 ? "" : "s"}`}
      status={blocked > 0 ? { tone: "warn", label: `${blocked} need attention` } : { tone: "ok", label: `${count}` }}
      action={loadError ? undefined : <AddButton label="Add a snapshot policy" text="New policy" onClick={add} />}
    >
      {loadError && (
        <div className="flex flex-col items-start gap-2 rounded-lg bg-warning/5 p-4 ring-1 ring-warning/25" data-testid="snapshot-policies-error">
          <p className="text-sm text-foreground">Could not load the snapshot policies.</p>
          <p className="text-xs text-muted-foreground">
            {loadError}. If this machine's storage service has not been updated to a version with snapshot policies, update it and retry.
          </p>
          <Button size="sm" variant="outline" className="rounded-lg" onClick={load}>
            Retry
          </Button>
        </div>
      )}
      <section className="flex flex-col gap-2" data-testid="snapshot-policies">
        {cfg && policies.length === 0 ? (
          <div className="flex flex-col items-start gap-2 well p-4">
            <p className="text-sm text-foreground">No snapshot policy yet.</p>
            <p className="text-xs text-muted-foreground">
              A policy snapshots a pool or one folder on its own schedule and keeps the newest ones, for example a whole pool monthly and a working folder every two weeks.
            </p>
            <Button size="sm" className="rounded-lg" onClick={add} disabled={roots.length === 0}>
              Add a policy
            </Button>
          </div>
        ) : (
          policies.map((p) => <PolicyRow key={p.id} policy={p} onOpen={() => setEditing(p)} />)
        )}
      </section>

      <section className="flex flex-col gap-2" data-testid="snapshot-list">
        <h3 className="pt-1 text-xs font-medium text-muted-foreground">Recent snapshots</h3>
        {shown.length === 0 ? (
          <p className="text-sm text-muted-foreground">No snapshots.</p>
        ) : (
          <>
            {shown.map((s) => (
              <SnapshotItem key={s.id} snapshot={s} policy={policyOfSnapshot(s.path, policies)?.name} onOpen={() => setBrowsing(s.path)} />
            ))}
            {hidden > 0 && !all && (
              <Button size="sm" variant="ghost" className="self-center rounded-lg text-xs" onClick={() => setAll(true)}>
                Show all {count}
              </Button>
            )}
          </>
        )}
      </section>

      {editing && (
        <SnapshotPolicySheet
          policy={editing}
          roots={roots}
          onClose={() => {
            setEditing(null)
            load()
          }}
          onSaved={setCfg}
          onDelete={(p) => {
            setEditing(null)
            setDeleting(p)
          }}
        />
      )}
      {browsing && <SnapshotBrowser snapshot={browsing} onClose={() => setBrowsing("")} />}
      {deleting && (
        <DeletePolicyDialog
          policy={deleting}
          onClose={() => setDeleting(null)}
          onDone={() => {
            setDeleting(null)
            load()
          }}
        />
      )}
    </CardShell>
  )
}

function PolicyRow({ policy, onOpen }: { policy: SnapshotPolicy; onOpen: () => void }) {
  const state = policyState(policy)
  return (
    <article className="flex flex-col gap-3 well p-4" data-testid="snapshot-policy-row">
      <header className="flex items-start gap-3">
        <GlyphTile icon={CameraIcon} hue={state.tone === "ok" ? "blue" : "ink"} size="md" />
        <div className="min-w-0 flex-1">
          <p className="truncate text-[15px] leading-5 font-semibold text-foreground">{policy.name}</p>
          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground">{policy.path}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <StatusBadge tone={state.tone} className="mr-1" compact>
            {state.label}
          </StatusBadge>
          <Button variant="ghost" size="icon-sm" onClick={onOpen} aria-label={`Edit snapshot policy ${policy.name}`} title="Schedule, retention, run now, delete">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>
      <div className="flex flex-wrap gap-1.5">
        <Chip>{scheduleText(policy)}</Chip>
        <Chip>Keep {policy.keep}</Chip>
        <Chip>{policy.count} held</Chip>
        {policy.enabled && policy.nextRun && (
          <Chip title={new Date(policy.nextRun).toLocaleString()}>
            Next {new Date(policy.nextRun).toLocaleString([], { dateStyle: "short", timeStyle: "short" })}
          </Chip>
        )}
      </div>
    </article>
  )
}
