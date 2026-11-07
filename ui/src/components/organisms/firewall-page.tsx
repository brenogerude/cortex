import { useCallback, useEffect, useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { StatusBadge } from "@/components/atoms/status-badge"
import { ToggleSwitch } from "@/components/atoms/toggle-switch"
import { FormField } from "@/components/molecules/form-field"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { useModuleChange } from "@/hooks/modules-context"
import { confirmGateway, FirewallError, getFirewall, getGateway, revertGateway, setFirewall } from "@/lib/api"
import { aliasError, configOf, isolationOf, moveRule, ruleError, ruleText, splitMembers, withIsolation } from "@/lib/firewall"
import { secondsLeft } from "@/lib/gateway"
import { ArrowDownIcon, ArrowUpIcon, DeleteIcon, Icon, LoadingIcon, LockIcon, PlusIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"
import type { FirewallConfig, FirewallData, FwAlias, FwRule, GatewayData, StaticRoute } from "@/lib/types"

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
          <Button variant="ghost" onClick={onCancel}>Cancel</Button>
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
          <Button variant="ghost" onClick={onCancel}>Cancel</Button>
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
          <Button variant="ghost" onClick={onCancel}>Cancel</Button>
          <Button disabled={!ok} onClick={() => onSave(r)}>Apply</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// FirewallPage is the router's firewall: aliases, ordered rules with their
// hit counts, one switch per LAN device to isolate it, and static routes.
// Every change applies at once and is undone unless kept, like the rest of
// the Network page.
export function FirewallPage() {
  const [fw, setFw] = useState<FirewallData | null>(null)
  const [gw, setGw] = useState<GatewayData | null>(null)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [now, setNow] = useState(() => Date.now())
  const [editRule, setEditRule] = useState<{ rule: FwRule; index: number } | null>(null)
  const [editAlias, setEditAlias] = useState<FwAlias | null | "new">(null)
  const [addRoute, setAddRoute] = useState(false)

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

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Icon icon={LockIcon} size={18} className="text-brand" />
        <p className="text-sm text-muted-foreground">Rules for the traffic this router forwards (LAN to WAN, VPN, routes). The server itself is not filtered.</p>
        <StatusBadge className="ml-auto" tone={fw.rules.some((r) => r.enabled) ? (fw.applied ? "ok" : "warn") : "idle"}>
          {fw.rules.some((r) => r.enabled) ? (fw.applied ? "In force" : "Not applied") : "No rules"}
        </StatusBadge>
        {fw.dropped > 0 && <span className="text-xs text-danger" data-testid="dropped">{fw.dropped} packets blocked</span>}
      </div>

      {pending && (
        <Panel className="flex flex-wrap items-center gap-3 border border-warning/25 bg-warning/5" data-testid="pending-banner" role="status">
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium text-foreground">Applied: {pending.summary}</p>
            <p className="text-xs text-muted-foreground">Reverting in <span className="num">{left}</span>s unless you keep it.</p>
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" className="rounded-lg" disabled={busy} onClick={() => void decide(false)}>Revert now</Button>
            <Button className="rounded-lg" disabled={busy} onClick={() => void decide(true)}>Keep</Button>
          </div>
        </Panel>
      )}

      <Panel className="flex flex-col gap-3" data-testid="rules-panel">
        <header className="flex items-center gap-2">
          <h2 className="text-sm font-medium text-foreground">Rules</h2>
          <span className="text-xs text-muted-foreground">top to bottom, first match wins</span>
          <Button size="sm" className="ml-auto rounded-lg" disabled={locked} onClick={() => setEditRule({ rule: NEW_RULE, index: -1 })}>
            <Icon icon={PlusIcon} size={14} /> Add rule
          </Button>
        </header>
        {fw.rules.length === 0 ? (
          <p className="text-sm text-muted-foreground">No rules: everything the router forwards passes.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Rule</TableHead>
                <TableHead className="text-right">Hits</TableHead>
                <TableHead className="text-right">On</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {fw.rules.map((r, i) => (
                <TableRow key={r.id || i} data-testid="rule-row">
                  <TableCell className="w-full max-w-0">
                    <button type="button" className="block w-full truncate rounded-md text-left text-sm font-medium text-foreground outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50" disabled={locked}
                      onClick={() => setEditRule({ rule: r, index: i })}>
                      {r.name || r.id}
                    </button>
                    <p className={`truncate font-mono text-xs ${r.action === "block" ? "text-danger" : "text-muted-foreground"}`}>{ruleText(r)}</p>
                  </TableCell>
                  <TableCell className="num text-right text-xs">{r.hits}</TableCell>
                  <TableCell>
                    <div className="flex items-center justify-end gap-0.5">
                      <Button variant="ghost" size="icon-sm" aria-label={`Move ${r.name || r.id} up`} disabled={locked || i === 0}
                        onClick={() => void save({ ...cfg, rules: moveRule(cfg.rules, i, -1) }, "Rule moved")}><Icon icon={ArrowUpIcon} size={14} /></Button>
                      <Button variant="ghost" size="icon-sm" aria-label={`Move ${r.name || r.id} down`} disabled={locked || i === fw.rules.length - 1}
                        onClick={() => void save({ ...cfg, rules: moveRule(cfg.rules, i, 1) }, "Rule moved")}><Icon icon={ArrowDownIcon} size={14} /></Button>
                      <ToggleSwitch aria-label={`Rule ${r.name || r.id} on`} checked={r.enabled} disabled={locked}
                        onChange={(v) => void save({ ...cfg, rules: cfg.rules.map((x, j) => (j === i ? { ...x, enabled: v } : x)) }, v ? "Rule on" : "Rule off")} />
                      <Button variant="ghost" size="icon-sm" aria-label={`Remove ${r.name || r.id}`} disabled={locked}
                        onClick={() => void save({ ...cfg, rules: cfg.rules.filter((_, j) => j !== i) }, "Rule removed")}><Icon icon={DeleteIcon} size={14} /></Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>

      {devices.length > 0 && (
        <Panel className="flex flex-col gap-3" data-testid="isolation-panel">
          <header>
            <h2 className="text-sm font-medium text-foreground">Device isolation</h2>
            <p className="text-xs text-muted-foreground">An isolated device cannot open connections through the router (to the internet, the VPN or other networks).</p>
          </header>
          <div className="grid gap-2 sm:grid-cols-2">
            {devices.map((d) => {
              const iso = !!isolationOf(fw.rules, d.ip)
              const label = d.hostname || d.ip
              return (
                <div key={d.ip} className="flex items-center justify-between gap-3 well px-3 py-2.5" data-testid="device-row">
                  <div className="min-w-0">
                    <p className="truncate text-sm text-foreground">{label}</p>
                    <p className="font-mono text-xs text-muted-foreground">{d.ip}</p>
                  </div>
                  {iso && <StatusBadge tone="bad">Isolated</StatusBadge>}
                  <ToggleSwitch aria-label={`Isolate ${label}`} checked={iso} disabled={locked}
                    onChange={(v) => void save(withIsolation(cfg, d.ip, label, v), v ? `${label} isolated` : `${label} back on the network`)} />
                </div>
              )
            })}
          </div>
        </Panel>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel className="flex flex-col gap-3" data-testid="aliases-panel">
          <header className="flex items-center gap-2">
            <h2 className="text-sm font-medium text-foreground">Aliases</h2>
            <Button size="sm" variant="ghost" className="ml-auto rounded-lg" disabled={locked} onClick={() => setEditAlias("new")}>
              <Icon icon={PlusIcon} size={14} /> Add
            </Button>
          </header>
          <ul className="flex flex-col gap-2 text-sm">
            {[...fw.builtins.map((b) => ({ ...b, builtin: true })), ...fw.aliases.map((a) => ({ ...a, builtin: false }))].map((a) => (
              <li key={a.name} className="flex items-start gap-2">
                <div className="min-w-0 flex-1">
                  <p className="font-medium text-foreground">{a.name}{a.builtin && <span className="ml-2 text-xs font-normal text-muted-foreground">Built in</span>}</p>
                  <p className="truncate font-mono text-xs text-muted-foreground">{a.members.join(", ")}{a.note ? ` - ${a.note}` : ""}</p>
                </div>
                {!a.builtin && (
                  <>
                    <Button variant="ghost" size="sm" disabled={locked} onClick={() => setEditAlias(a)}>Change</Button>
                    <Button variant="ghost" size="icon-sm" aria-label={`Remove alias ${a.name}`} disabled={locked}
                      onClick={() => void save({ ...cfg, aliases: cfg.aliases.filter((x) => x.name !== a.name) }, `Alias ${a.name} removed`)}>
                      <Icon icon={DeleteIcon} size={14} />
                    </Button>
                  </>
                )}
              </li>
            ))}
          </ul>
        </Panel>

        <Panel className="flex flex-col gap-3" data-testid="routes-panel">
          <header className="flex items-center gap-2">
            <h2 className="text-sm font-medium text-foreground">Static routes</h2>
            <Button size="sm" variant="ghost" className="ml-auto rounded-lg" disabled={locked} onClick={() => setAddRoute(true)}>
              <Icon icon={PlusIcon} size={14} /> Add
            </Button>
          </header>
          {fw.routes.length === 0 ? (
            <p className="text-sm text-muted-foreground">No static routes.</p>
          ) : (
            <ul className="flex flex-col gap-2 text-sm">
              {fw.routes.map((r) => (
                <li key={r.dst} className="flex items-center gap-2" data-testid="route-row">
                  <div className="min-w-0 flex-1">
                    <p className="font-mono text-xs text-foreground">{r.dst} via {r.via}{r.dev ? ` dev ${r.dev}` : ""}</p>
                    {r.note && <p className="text-xs text-muted-foreground">{r.note}</p>}
                  </div>
                  <StatusBadge tone={r.active ? "ok" : "warn"}>{r.active ? "Active" : "Missing"}</StatusBadge>
                  <Button variant="ghost" size="icon-sm" aria-label={`Remove route ${r.dst}`} disabled={locked}
                    onClick={() => void save({ ...cfg, routes: cfg.routes.filter((x) => x.dst !== r.dst) }, `Route ${r.dst} removed`)}>
                    <Icon icon={DeleteIcon} size={14} />
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>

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
