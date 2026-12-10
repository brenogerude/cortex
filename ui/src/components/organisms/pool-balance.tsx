import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { NativeSelect } from "@/components/atoms/native-select"
import { DetailSection } from "@/components/molecules/detail-sheet"
import { Banner, ConfirmField, PlanView } from "@/components/molecules/pool-plan"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { usePoolFlow } from "@/hooks/use-pool-flow"
import { controlPoolBalance, poolBalance, startPoolBalance } from "@/lib/api"
import { toast } from "@/lib/toast"
import type { PoolBalance as Data } from "@/lib/types"

const POLL_MS = 5000
const USAGES = [10, 25, 50, 75]

type Kind = "compact" | "full" | "convert"

// profileText names a block-group profile the way the rest of the UI does:
// "raid1c3" -> "RAID 1C3", "dup" -> "DUP", "single" -> "Single".
export function profileText(p: string): string {
  if (p.startsWith("raid")) return `RAID ${p.slice(4).toUpperCase()}`
  if (p === "dup") return "DUP"
  return p.charAt(0).toUpperCase() + p.slice(1)
}

const listText = (ps: string[]) => (ps.length ? ps.map(profileText).join(" + ") : "-")

function errText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}

// PoolBalance is the Balance section of a mounted pool: the profiles its data,
// metadata and system chunks use, a running balance with pause, resume and
// cancel, and the three ways to start one (compact, full, change RAID level).
export function PoolBalance({ uuid, name }: { uuid: string; name: string }) {
  const [data, setData] = useState<Data | null>(null)
  const [error, setError] = useState("")
  const [kind, setKind] = useState<Kind | null>(null)

  const load = useCallback(() => {
    poolBalance(uuid)
      .then((d) => {
        setData(d)
        setError("")
      })
      .catch((e) => setError(errText(e)))
  }, [uuid])
  useEffect(load, [load])

  const running = !!data?.running
  useEffect(() => {
    if (!running) return
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [running, load])

  async function control(action: "pause" | "resume" | "cancel", done: string) {
    try {
      await controlPoolBalance(uuid, action)
      toast.success(done)
      load()
    } catch (e) {
      toast.error(`Could not ${action} the balance`, errText(e))
    }
  }

  const mixed = !!data && (data.data.length > 1 || data.metadata.length > 1)
  const pct = data && data.left >= 0 ? 100 - data.left : null

  return (
    <DetailSection title="Balance">
      <div className="flex flex-col gap-2" data-testid="pool-balance">
        {error ? (
          <p className="text-xs text-warning" data-testid="pool-balance-error">{error}</p>
        ) : !data ? (
          <p className="text-xs text-muted-foreground">Reading balance...</p>
        ) : (
          <>
            <div className="well px-3.5 py-3">
              <FigureStrip className="sm:grid-cols-3">
                <Figure label="Data" value={listText(data.data)} tone={data.data.length > 1 ? "warn" : "ok"} />
                <Figure label="Metadata" value={listText(data.metadata)} tone={data.metadata.length > 1 ? "warn" : "ok"} />
                <Figure label="System" value={listText(data.system)} />
              </FigureStrip>
            </div>
            {mixed && !running && (
              <p className="text-xs text-warning">
                Some chunks still use an older profile: a convert was stopped part-way. Start the same RAID level change again to finish it.
              </p>
            )}
            {running ? (
              <div className="flex flex-col gap-2 rounded-lg bg-warning/10 px-3.5 py-2.5 ring-1 ring-warning/25" data-testid="pool-balance-running">
                <p className="text-xs font-medium text-foreground">
                  {data.paused ? "Balance paused" : "Balance running"}
                  {pct !== null && `: ${pct}% done`}
                  {data.total > 0 && ` (${data.done} of about ${data.total} chunks)`}
                </p>
                {pct !== null && (
                  <div className="h-1.5 overflow-hidden rounded-full bg-muted">
                    <div className="h-full rounded-full bg-warning" style={{ width: `${pct}%` }} />
                  </div>
                )}
                <div className="flex flex-wrap gap-2">
                  {data.paused ? (
                    <Button size="sm" variant="outline" className="rounded-lg" onClick={() => void control("resume", "Balance resumed")}>Resume</Button>
                  ) : (
                    <Button size="sm" variant="outline" className="rounded-lg" onClick={() => void control("pause", "Balance paused; resume it any time")}>Pause</Button>
                  )}
                  <Button size="sm" variant="outline" className="rounded-lg"
                    onClick={() => void control("cancel", "Balance cancelled; chunks already done stay done")}>Cancel balance</Button>
                </div>
              </div>
            ) : (
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setKind("compact")}>Compact</Button>
                <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setKind("full")}>Full balance</Button>
                <Button size="sm" variant="outline" className="rounded-lg" onClick={() => setKind("convert")}>Change RAID level</Button>
              </div>
            )}
            <p className="text-xs text-muted-foreground">
              Compact gives back space held by half-empty chunks, the usual fix when the pool says full before its disks are. Full balance spreads data evenly after adding disks. Changing the RAID level rewrites the data in the new layout.
            </p>
          </>
        )}
      </div>
      {kind && data && (
        <BalanceDialog
          key={kind}
          uuid={uuid}
          pool={name}
          kind={kind}
          data={data}
          onClose={() => {
            setKind(null)
            load()
          }}
        />
      )}
    </DetailSection>
  )
}

const TITLES: Record<Kind, string> = { compact: "Compact", full: "Full balance", convert: "Change RAID level" }

function BalanceDialog({ uuid, pool, kind, data, onClose }: { uuid: string; pool: string; kind: Kind; data: Data; onClose: () => void }) {
  const [usage, setUsage] = useState(25)
  const [dataTo, setDataTo] = useState("")
  const [metaTo, setMetaTo] = useState("")
  const [confirm, setConfirm] = useState("")
  const flow = usePoolFlow((dryRun, c) => startPoolBalance(uuid, { kind, usage, data: dataTo, metadata: metaTo, dryRun, confirm: c }))
  const needsName = kind !== "compact"
  const ready = kind !== "convert" || dataTo !== "" || metaTo !== ""

  async function run() {
    if (await flow.execute(confirm)) toast.success(`${TITLES[kind]} started on ${pool}; it runs in the background`)
  }

  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent className="surface max-h-[90vh] overflow-y-auto rounded-xl sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{TITLES[kind]} - {pool}</DialogTitle>
          <DialogDescription>
            {data.devices} disks - data {listText(data.data)}, metadata {listText(data.metadata)}
          </DialogDescription>
        </DialogHeader>

        {flow.stage === "form" && (
          <div className="flex flex-col gap-3 py-1">
            {kind === "compact" && (
              <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                Repack chunks filled at most
                <NativeSelect aria-label="Usage threshold" value={usage} onChange={(e) => setUsage(Number(e.target.value))}>
                  {USAGES.map((u) => <option key={u} value={u}>{u}%</option>)}
                </NativeSelect>
                <span className="text-xs font-normal text-muted-foreground">Start low: 10-25% finishes in minutes and frees most of the waste.</span>
              </label>
            )}
            {kind === "full" && (
              <p className="text-sm text-muted-foreground">Every chunk is rewritten and spread over all {data.devices} disks, keeping the RAID level. Takes hours on a full pool.</p>
            )}
            {kind === "convert" && (
              <>
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Data
                  <NativeSelect aria-label="Data profile" value={dataTo} onChange={(e) => setDataTo(e.target.value)}>
                    <option value="">Keep {listText(data.data)}</option>
                    {data.dataTargets.map((p) => <option key={p} value={p}>{profileText(p)}</option>)}
                  </NativeSelect>
                </label>
                <label className="flex flex-col gap-1.5 text-sm font-medium text-foreground">
                  Metadata
                  <NativeSelect aria-label="Metadata profile" value={metaTo} onChange={(e) => setMetaTo(e.target.value)}>
                    <option value="">Keep {listText(data.metadata)}</option>
                    {data.metadataTargets.map((p) => <option key={p} value={p}>{profileText(p)}</option>)}
                  </NativeSelect>
                </label>
                <p className="text-xs text-muted-foreground">
                  Only levels this pool's {data.devices} disks can hold are listed. Metadata should survive at least as many failed disks as data.
                </p>
              </>
            )}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        {flow.stage !== "form" && flow.plan && (
          <div className="flex flex-col gap-3 py-1">
            <Banner tone={kind === "convert" ? "danger" : "warn"} title="Before you continue" items={flow.plan.warnings} />
            <PlanView plan={flow.plan} />
            {flow.stage === "review" && needsName && <ConfirmField name={flow.plan.confirm} value={confirm} onChange={setConfirm} />}
            {flow.error && <p className="text-sm text-danger">{flow.error}</p>}
          </div>
        )}

        <DialogFooter>
          {flow.stage === "form" && (
            <>
              <Button variant="outline" onClick={onClose} className="rounded-lg">Cancel</Button>
              <Button onClick={flow.review} disabled={!ready || flow.busy} className="rounded-lg">Review plan</Button>
            </>
          )}
          {flow.stage === "review" && (
            <>
              <Button variant="outline" onClick={flow.back} className="rounded-lg">Back</Button>
              <Button variant={needsName ? "destructive" : "default"} onClick={run}
                disabled={flow.busy || (needsName && confirm !== flow.plan?.confirm)} className="rounded-lg">
                {flow.busy ? "Working..." : `Start ${TITLES[kind].toLowerCase()}`}
              </Button>
            </>
          )}
          {flow.stage === "done" && <Button onClick={onClose} className="rounded-lg">Close</Button>}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
