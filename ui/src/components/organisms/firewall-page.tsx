import { useCallback, useEffect, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { AliasRow, AliasSheet, RouteRow, RouteSheet, RuleRow, RuleSheet, ruleLabel } from "@/components/molecules/firewall-items"
import { FormField } from "@/components/molecules/form-field"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { useModuleChange } from "@/hooks/modules-context"
import { confirmGateway, FirewallError, getFirewall, getGateway, revertGateway, setFirewall } from "@/lib/api"
import { aliasError, configOf, isolationOf, moveRule, ruleError, ruleText, splitMembers, withIsolation } from "@/lib/firewall"
import { secondsLeft } from "@/lib/gateway"
import { paginate } from "@/lib/health"
import { Icon, LoadingIcon, LockIcon, NetworkIcon, PlusIcon, ShieldIcon, UserIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { FirewallConfig, FirewallData, FwAlias, FwRule, GatewayData, StaticRoute } from "@/lib/types"

const PAGE = 10

const NEW_RULE: FwRule = { id: "", name: "", enabled: true, action: "block", from: "any", to: "any", proto: "any", hits: 0 }

// Choice is a small segmented control.
function Choice<T extends string>({ value, options, onChange, label }: { value: T; options: T[]; onChange: (v: T) => void; label: string }) {
  return (
    <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <Button key={o} type="button" size="sm" variant={value === o ? "default" : "outline"} role="radio" aria-checked={value === o} onClick={() => onChange(o)}>
          {o}
        </Button>
      ))}
    </div>
  )
}

function RuleDialog({ rule, ends, aliases, hasLan, onCancel, onSave }: {
  rule: FwRule; ends: string[]; aliases: string[]; hasLan: boolean; onCancel: () => void; onSave: (r: FwRule) => void
}) {
  const [r, setR] = useState(rule)
  const err = ruleError(r, aliases, hasLan)
  return (
    <Dialog open onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{rule.id ? "Change rule" : "Add rule"}</DialogTitle>
          <DialogDescription>Rules apply top to bottom to traffic the router forwards; the first match wins. Replies to allowed connections always pass.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <FormField id="fw-name" label="Name">
            <Input id="fw-name" value={r.name} placeholder="kids: web only" onChange={(e) => setR({ ...r, name: e.target.value })} />
          </FormField>
          <FormField id="fw-action" label="Action">
            <Choice label="Action" value={r.action as "allow" | "block"} options={["allow", "block"]} onChange={(v) => setR({ ...r, action: v })} />
          </FormField>
          <div className="grid gap-3 sm:grid-cols-2">
            <FormField id="fw-from" label="From" hint="any, lan, an alias, or an address">
              <Input id="fw-from" list="fw-ends" value={r.from} onChange={(e) => setR({ ...r, from: e.target.value.trim() })} />
            </FormField>
            <FormField id="fw-to" label="To">
              <Input id="fw-to" list="fw-ends" value={r.to} onChange={(e) => setR({ ...r, to: e.target.value.trim() })} />
            </FormField>
            <datalist id="fw-ends">{ends.map((e) => <option key={e} value={e} />)}</datalist>
          </div>
          <FormField id="fw-proto" label="Protocol">
            <Choice label="Protocol" value={r.proto as "any" | "tcp" | "udp" | "icmp"} options={["any", "tcp", "udp", "icmp"]}
              onChange={(v) => setR({ ...r, proto: v, ports: v === "tcp" || v === "udp" ? r.ports : "" })} />
          </FormField>
          {(r.proto === "tcp" || r.proto === "udp") && (
            <FormField id="fw-ports" label="Destination ports" hint="Empty: every port. Like 80,443 or 8000:8100.">
              <Input id="fw-ports" value={r.ports ?? ""} onChange={(e) => setR({ ...r, ports: e.target.value.replace(/\s/g, "") })} />
            </FormField>
          )}
          {err && <p className="text-xs text-danger" role="alert">{err}</p>}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button disabled={err !== ""} onClick={() => onSave(r)}>Apply</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function AliasDialog({ alias, taken, onCancel, onSave }: { alias: FwAlias | null; taken: string[]; onCancel: () => void; onSave: (a: FwAlias) => void }) {
  const [name, setName] = useState(alias?.name ?? "")
  const [text, setText] = useState((alias?.members ?? []).join(", "))
  const [note, setNote] = useState(alias?.note ?? "")
  const members = splitMembers(text)
  const err = aliasError(name, members, taken.filter((t) => t !== alias?.name))
  return (
    <Dialog open onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{alias ? `Change ${alias.name}` : "Add alias"}</DialogTitle>
          <DialogDescription>A name for a group of addresses, used by rules in place of the addresses.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <FormField id="al-name" label="Name"><Input id="al-name" value={name} disabled={!!alias} onChange={(e) => setName(e.target.value.trim())} /></FormField>
          <FormField id="al-members" label="Addresses" hint="IPv4 addresses or subnets, separated by commas or lines.">
            <textarea id="al-members" className="min-h-20 w-full rounded-lg border border-input bg-transparent p-2 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50" value={text} onChange={(e) => setText(e.target.value)} />
          </FormField>
          <FormField id="al-note" label="Note"><Input id="al-note" value={note} onChange={(e) => setNote(e.target.value)} /></FormField>
          {(name !== "" || text !== "") && err && <p className="text-xs text-danger" role="alert">{err}</p>}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button disabled={err !== ""} onClick={() => onSave({ name, members, note })}>Apply</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function RouteDialog({ links, onCancel, onSave }: { links: string[]; onCancel: () => void; onSave: (r: StaticRoute) => void }) {
  const [r, setR] = useState<StaticRoute>({ dst: "", via: "", dev: "", note: "", active: false })
  const ok = /^\d+\.\d+\.\d+\.\d+\/\d+$/.test(r.dst) && /^\d+\.\d+\.\d+\.\d+$/.test(r.via)
  return (
    <Dialog open onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add static route</DialogTitle>
          <DialogDescription>Send a subnet through another gateway. A route that would carry the address you reach Cortex on is refused.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <FormField id="rt-dst" label="Subnet"><Input id="rt-dst" placeholder="10.9.0.0/24" value={r.dst} onChange={(e) => setR({ ...r, dst: e.target.value.trim() })} /></FormField>
          <FormField id="rt-via" label="Gateway"><Input id="rt-via" placeholder="192.168.1.5" value={r.via} onChange={(e) => setR({ ...r, via: e.target.value.trim() })} /></FormField>
          <FormField id="rt-dev" label="Interface" hint="Empty: the one the gateway is reached on.">
            <Choice label="Interface" value={r.dev ?? ""} options={["", ...links]} onChange={(v) => setR({ ...r, dev: v })} />
          </FormField>
          <FormField id="rt-note" label="Note"><Input id="rt-note" value={r.note ?? ""} onChange={(e) => setR({ ...r, note: e.target.value })} /></FormField>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button disabled={!ok} onClick={() => onSave(r)}>Apply</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// FirewallPage is the router's firewall: aliases, ordered rules with their
// hit counts, one switch per LAN device to isolate it, and static routes.
// Every change applies at once and is undone unless kept, like the rest of
// the Connections page.
export function FirewallPage() {
  const [fw, setFw] = useState<FirewallData | null>(null)
  const [gw, setGw] = useState<GatewayData | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  const [editRule, setEditRule] = useState<{ rule: FwRule; index: number } | null>(null)
  const [editAlias, setEditAlias] = useState<FwAlias | null | "new">(null)
  const [addRoute, setAddRoute] = useState(false)
  const [rulePage, setRulePage] = useState(0)
  const [devicePage, setDevicePage] = useState(0)
  const [open, setOpen] = useState<{ kind: "rule" | "alias" | "route"; key: string } | null>(null)
  const [confirm, setConfirm] = useState<{ title: string; body: string; label: string; go: () => Promise<unknown> } | null>(null)

  const load = useCallback(async () => {
    try {
      const [f, g] = await Promise.all([getFirewall(), getGateway()])
      setFw(f)
      setGw(g)
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }, [])
  useModuleChange("network", () => void load())
  useEffect(() => {
    void load()
    const t = setInterval(() => void load(), 10000)
    return () => clearInterval(t)
  }, [load])

  const pending = fw?.pending
  const left = pending ? secondsLeft(pending.deadline, now) : 0
  useEffect(() => {
    if (!pending) return
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [pending])
  useEffect(() => {
    if (pending && left === 0) {
      const t = setTimeout(() => void load(), 1500)
      return () => clearTimeout(t)
    }
  }, [pending, left, load])

  async function save(next: FirewallConfig, ok: string) {
    setBusy(true)
    try {
      setFw(await setFirewall(next))
      setNow(Date.now())
      toast.success(ok, "Keep it within the countdown, or it is undone.")
      return true
    } catch (e) {
      if (e instanceof FirewallError && e.firewall) setFw(e.firewall)
      toast.error("Could not change the firewall", e instanceof Error ? e.message : String(e))
      return false
    } finally {
      setBusy(false)
    }
  }
  async function decide(keep: boolean) {
    setBusy(true)
    try {
      await (keep ? confirmGateway() : revertGateway())
      toast.success(keep ? "Change kept" : "Change reverted")
      await load()
    } catch (e) {
      toast.error(keep ? "Could not keep the change" : "Could not revert", e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  if (error && !fw) return <Panel className="text-sm text-danger">Could not load the firewall: {error}</Panel>
  if (!fw) {
    return (
      <Panel className="flex items-center justify-center text-muted-foreground">
        <Icon icon={LoadingIcon} size={22} className="animate-spin" />
      </Panel>
    )
  }
  const cfg = configOf(fw)
  const locked = busy || !!pending
  const aliasNames = fw.aliases.map((a) => a.name)
  const hasLan = fw.builtins.some((b) => b.name === "lan")
  const ends = [...fw.builtins.map((b) => b.name), ...aliasNames]
  const devices = gw?.clients ?? []
  const links = (gw?.links ?? []).map((l) => l.name)

  const enabled = fw.rules.filter((r) => r.enabled).length
  const isolated = devices.filter((d) => isolationOf(fw.rules, d.ip)).length
  const status = enabled ? (fw.applied ? { label: "In force", tone: "ok" as const } : { label: "Not applied", tone: "warn" as const }) : { label: "No rules", tone: "idle" as const }
  const ruleView = paginate(fw.rules, rulePage, PAGE)
  const deviceView = paginate(devices, devicePage, PAGE)
  const openRule = open?.kind === "rule" ? fw.rules.findIndex((r) => (r.id || ruleLabel(r)) === open.key) : -1
  const openAlias = open?.kind === "alias" ? fw.aliases.find((x) => x.name === open.key) : undefined
  const openRoute = open?.kind === "route" ? fw.routes.find((x) => x.dst === open.key) : undefined
  const usedBy = (name: string) => fw.rules.filter((r) => r.from === name || r.to === name).map(ruleLabel)
  const removeRule = (i: number) => {
    const r = fw.rules[i]
    setConfirm({
      title: `Remove the rule ${ruleLabel(r)}?`,
      body: `${ruleText(r)}. What it matched falls through to the rules below it. Applied at once, undone unless you keep it.`,
      label: "Remove rule",
      go: () => save({ ...cfg, rules: cfg.rules.filter((_, j) => j !== i) }, "Rule removed"),
    })
  }
  const removeAlias = (name: string) => setConfirm({
    title: `Remove the alias ${name}?`,
    body: "Rules can no longer name it. Applied at once, undone unless you keep it.",
    label: "Remove alias",
    go: () => save({ ...cfg, aliases: cfg.aliases.filter((x) => x.name !== name) }, `Alias ${name} removed`),
  })
  const removeRoute = (dst: string) => setConfirm({
    title: `Remove the route to ${dst}?`,
    body: `Traffic for ${dst} goes out of the default route again. Applied at once, undone unless you keep it.`,
    label: "Remove route",
    go: () => save({ ...cfg, routes: cfg.routes.filter((x) => x.dst !== dst) }, `Route ${dst} removed`),
  })

  return (
    <div className="flex flex-col gap-4">
      {pending && (
        <Panel className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="pending-banner" role="status">
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-foreground">Applied: {pending.summary}</p>
            <p className="text-xs text-muted-foreground">Reverting in <span className="num">{left}</span>s unless you keep it.</p>
          </div>
          <div className="flex gap-2">
            <Button variant="outline" className="rounded-lg" disabled={busy} onClick={() => void decide(false)}>Revert now</Button>
            <Button className="rounded-lg" disabled={busy} onClick={() => void decide(true)}>Keep</Button>
          </div>
        </Panel>
      )}

      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="firewall-summary">
        <FigureStrip>
          <Figure label="Firewall" value={status.label} sub="forwarded traffic only" tone={status.tone === "warn" ? "warn" : "ok"} />
          <Figure label="Rules" value={`${enabled} of ${fw.rules.length}`} sub="on, first match wins" />
          <Figure label="Blocked" value={String(fw.dropped)} sub="packets since applied" tone={fw.dropped > 0 ? "bad" : "ok"} testId="dropped" />
          <Figure label="Isolated" value={String(isolated)} sub={`of ${devices.length} LAN devices`} tone={isolated ? "warn" : "ok"} />
        </FigureStrip>
      </div>

      <Panel className="flex flex-col gap-4" data-testid="rules-panel">
        <SectionHead icon={LockIcon} hue="orange" title="Rules"
          sub="Traffic the router forwards (LAN to WAN, VPN, routes), top to bottom. The server itself is not filtered.">
          <Button size="sm" className="rounded-lg" disabled={locked} onClick={() => setEditRule({ rule: NEW_RULE, index: -1 })}>
            <Icon icon={PlusIcon} size={14} /> Add rule
          </Button>
        </SectionHead>
        {fw.rules.length === 0 ? (
          <p className="well px-3.5 py-3 text-sm text-muted-foreground">No rules: everything the router forwards passes.</p>
        ) : (
          <>
            <ul className="divide-y divide-line well">
              {ruleView.rows.map((r, k) => {
                const i = ruleView.from - 1 + k
                return (
                  <RuleRow key={r.id || i} r={r} first={i === 0} last={i === fw.rules.length - 1} locked={locked}
                    onMove={(by) => void save({ ...cfg, rules: moveRule(cfg.rules, i, by) }, "Rule moved")}
                    onToggle={(v) => void save({ ...cfg, rules: cfg.rules.map((x, j) => (j === i ? { ...x, enabled: v } : x)) }, v ? "Rule on" : "Rule off")}
                    onOpen={() => setOpen({ kind: "rule", key: r.id || ruleLabel(r) })} />
                )
              })}
            </ul>
            <Pager view={ruleView} total={fw.rules.length} onPage={setRulePage} testId="rules-pager" />
          </>
        )}
      </Panel>

      {devices.length > 0 && (
        <Panel className="flex flex-col gap-4" data-testid="isolation-panel">
          <SectionHead icon={ShieldIcon} hue="purple" title="Device isolation"
            sub="An isolated device cannot open connections through the router (to the internet, the VPN or other networks)" />
          <div className="grid gap-2 sm:grid-cols-2">
            {deviceView.rows.map((d) => {
              const iso = !!isolationOf(fw.rules, d.ip)
              const label = d.hostname || d.ip
              return (
                <div key={d.ip} className="flex items-center gap-3 well px-3 py-2.5" data-testid="device-row">
                  <GlyphTile icon={NetworkIcon} hue={iso ? "orange" : d.reachable ? "green" : "ink"} className={iso || d.reachable ? undefined : "opacity-50"} />
                  <div className="min-w-0 flex-1">
                    <p className="truncate text-sm font-medium text-foreground">{label}</p>
                    <p className="font-mono text-xs text-muted-foreground">{d.ip}</p>
                  </div>
                  {iso && <StatusBadge tone="bad">Isolated</StatusBadge>}
                  <ToggleSwitch aria-label={`Isolate ${label}`} checked={iso} disabled={locked}
                    onChange={(v) => void save(withIsolation(cfg, d.ip, label, v), v ? `${label} isolated` : `${label} back on the network`)} />
                </div>
              )
            })}
          </div>
          <Pager view={deviceView} total={devices.length} onPage={setDevicePage} testId="isolation-pager" />
        </Panel>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel className="flex flex-col gap-4" data-testid="aliases-panel">
          <SectionHead icon={UserIcon} hue="blue" title="Aliases" sub="Names for groups of addresses, used by rules">
            <Button size="sm" variant="outline" className="rounded-lg" disabled={locked} onClick={() => setEditAlias("new")}>
              <Icon icon={PlusIcon} size={14} /> Add
            </Button>
          </SectionHead>
          <ul className="divide-y divide-line well">
            {fw.builtins.map((b) => <AliasRow key={b.name} a={b} builtin />)}
            {fw.aliases.map((a) => <AliasRow key={a.name} a={a} builtin={false} onOpen={() => setOpen({ kind: "alias", key: a.name })} />)}
          </ul>
        </Panel>

        <Panel className="flex flex-col gap-4" data-testid="routes-panel">
          <SectionHead icon={NetworkIcon} hue="purple" title="Static routes" sub="Subnets sent through another gateway">
            <Button size="sm" variant="outline" className="rounded-lg" disabled={locked} onClick={() => setAddRoute(true)}>
              <Icon icon={PlusIcon} size={14} /> Add
            </Button>
          </SectionHead>
          {fw.routes.length === 0 ? (
            <p className="well px-3.5 py-3 text-sm text-muted-foreground">No static routes.</p>
          ) : (
            <ul className="divide-y divide-line well">
              {fw.routes.map((r) => <RouteRow key={r.dst} r={r} onOpen={() => setOpen({ kind: "route", key: r.dst })} />)}
            </ul>
          )}
        </Panel>
      </div>

      {openRule >= 0 && (
        <RuleSheet r={fw.rules[openRule]} position={openRule + 1} total={fw.rules.length} locked={locked} onClose={() => setOpen(null)}
          onEdit={() => setEditRule({ rule: fw.rules[openRule], index: openRule })} onRemove={() => removeRule(openRule)} />
      )}
      {openAlias && (
        <AliasSheet a={openAlias} usedBy={usedBy(openAlias.name)} locked={locked} onClose={() => setOpen(null)}
          onEdit={() => setEditAlias(openAlias)} onRemove={() => removeAlias(openAlias.name)} />
      )}
      {openRoute && <RouteSheet r={openRoute} locked={locked} onClose={() => setOpen(null)} onRemove={() => removeRoute(openRoute.dst)} />}
      {confirm && (
        <Dialog open onOpenChange={(v) => !v && setConfirm(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md">
            <DialogHeader>
              <DialogTitle>{confirm.title}</DialogTitle>
              <DialogDescription>{confirm.body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" onClick={() => setConfirm(null)} className="rounded-lg">Cancel</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={async () => { const c = confirm; setConfirm(null); await c.go() }}>
                {confirm.label}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
      {editRule && (
        <RuleDialog rule={editRule.rule} ends={ends} aliases={aliasNames} hasLan={hasLan} onCancel={() => setEditRule(null)}
          onSave={(r) => {
            const rules = editRule.index < 0 ? [...cfg.rules, r] : cfg.rules.map((x, j) => (j === editRule.index ? r : x))
            void save({ ...cfg, rules }, editRule.index < 0 ? "Rule added" : "Rule changed").then((ok) => ok && setEditRule(null))
          }} />
      )}
      {editAlias && (
        <AliasDialog alias={editAlias === "new" ? null : editAlias} taken={aliasNames} onCancel={() => setEditAlias(null)}
          onSave={(a) => {
            const aliases = editAlias === "new" ? [...cfg.aliases, a] : cfg.aliases.map((x) => (x.name === a.name ? a : x))
            void save({ ...cfg, aliases }, `Alias ${a.name} saved`).then((ok) => ok && setEditAlias(null))
          }} />
      )}
      {addRoute && (
        <RouteDialog links={links} onCancel={() => setAddRoute(false)}
          onSave={(r) => void save({ ...cfg, routes: [...cfg.routes, r] }, `Route ${r.dst} added`).then((ok) => ok && setAddRoute(false))} />
      )}
    </div>
  )
}
