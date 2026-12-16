import { useCallback, useEffect, useRef, useState } from "react"

import { Figure, FigureStrip } from "@/components/atoms/figure"
import { InstanceCard, SERVICE, instanceName, instanceTone, serviceKind } from "@/components/molecules/instance-item"
import { ActionButton } from "@/components/molecules/action-button"
import { FormField } from "@/components/molecules/form-field"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { joinedModules, joinError, joinPorts, linkError } from "@/lib/agents"
import { addService, createJoin, getAgents, getMembership, getSyncStatus, linkAgent, powerInstance, removeService, renameNode, refreshSpecs, restoreDataset, unlinkNode, updateNode, type PowerAction } from "@/lib/api"
import { toast } from "@/lib/toast"
import { copyText } from "@/lib/clipboard"
import { POLL_MS, useNodes } from "@/hooks/use-nodes"
import { useNode } from "@/hooks/use-node"
import { advanceRun, startRun, type UpdateRun } from "@/lib/update-run"
import { AlertIcon, CheckIcon, CopyIcon, Icon, PlusIcon } from "@/lib/icons"
import { groupHosts, type Host } from "@/lib/node"
import type { AgentLinkRequest, AgentsData, DatasetSync, JoinRequest, JoinTicket, NodeSummary, NodeSync, SyncStatus } from "@/lib/types"

// PowerDialog confirms restarting or shutting down an instance's machine,
// saying what goes with it: this page when it is the instance serving it,
// the cluster when it is the master.
function PowerDialog({ target, busy, onNode, hostLabel, onCancel, onConfirm }: {
  target: { h: Host; action: PowerAction } | null
  busy: boolean
  onNode: boolean
  hostLabel: (h: Host) => string
  onCancel: () => void
  onConfirm: () => void
}) {
  const h = target?.h
  const reboot = target?.action === "reboot"
  const verb = reboot ? "Restart" : "Shut down"
  const isMaster = !!h?.members.some((m) => m.role === "master")
  const consequences: string[] = []
  if (h?.self) consequences.push(reboot ? "This page stops answering until it is back, about a minute." : "This page goes away with it.")
  if (isMaster && !onNode) consequences.push(reboot ? "The nodes keep running; they are managed again once it is back." : "The nodes keep running, unmanaged, until it is turned on again.")
  if (!reboot) consequences.push("Turning it back on needs its power button (or Wake-on-LAN); Cortex cannot.")
  return (
    <Dialog open={target !== null} onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{verb} {h && hostLabel(h)}?</DialogTitle>
          <DialogDescription>
            The whole machine {reboot ? "restarts" : "powers off"}, with every service on it. {consequences.join(" ")}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button variant={reboot ? "default" : "destructive"} disabled={busy} onClick={onConfirm}>{busy ? `${verb}...` : verb}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// CommandBlock is a shell command to paste on another machine, with a copy
// button (the UI is plain http on the LAN, so copyText has a fallback).
function CommandBlock({ command, label }: { command: string; label: string }) {
  const [copied, setCopied] = useState<"" | "ok" | "fail">("")
  return (
    <div className="flex items-start gap-2 well p-3">
      <code className="min-w-0 flex-1 whitespace-pre-wrap break-all font-mono text-xs">{command}</code>
      <Button type="button" size="sm" variant="outline" aria-label={`Copy: ${label}`}
        onClick={async () => setCopied((await copyText(command)) ? "ok" : "fail")}>
        <Icon icon={copied === "ok" ? CheckIcon : CopyIcon} size={14} />
        {copied === "fail" ? "Select and copy" : copied === "ok" ? "Copied" : "Copy"}
      </Button>
    </div>
  )
}

const EMPTY_SIM: AgentLinkRequest = { name: "", host: "local", port: 9450, capabilities: ["network"], simulated: true }
const EMPTY_JOIN: JoinRequest = { name: "", port: 9443 }

// JoinSteps shows a join command and waits for the machine to come up.
// onJoined is read through a ref: the page re-renders every few seconds with
// a new callback, and restarting the poll on each would reset its 3 s timer
// before it ever fired.
export function JoinSteps({ ticket, onJoined }: { ticket: JoinTicket; onJoined: (d: AgentsData) => void }) {
  // modules: what the node detected and now exports (null until it joined).
  const [modules, setModules] = useState<string[] | null>(null)
  const joined = useRef(onJoined)
  joined.current = onJoined
  useEffect(() => {
    let stop = false
    const poll = async () => {
      try {
        const d = await getAgents()
        const names = new Set(d.agents.map((a) => a.name))
        if (!stop && ticket.agents.every((n) => names.has(n))) {
          setModules(joinedModules(ticket.node, d.agents))
          joined.current(d)
          return
        }
      } catch {
        // keep waiting; the dialog says what it waits for
      }
      if (!stop) timer = setTimeout(() => void poll(), 3000)
    }
    let timer = setTimeout(() => void poll(), 3000)
    return () => {
      stop = true
      clearTimeout(timer)
    }
  }, [ticket])
  const until = new Date(ticket.expiresAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
  return (
    <section aria-label="Join command" className="flex flex-col gap-2">
      <p className="text-sm">On the new machine, as a user that can use sudo, run:</p>
      <CommandBlock command={ticket.command} label="join command" />
      {ticket.insecure && (
        <p className="flex items-start gap-1.5 text-xs text-warning" role="alert">
          <Icon icon={AlertIcon} size={13} className="mt-0.5 shrink-0" />
          This master serves plain HTTP: the join command and programs can be tampered with on the network. Turn HTTPS on in Security first.
        </p>
      )}
      <ul className="list-disc pl-4 text-xs text-muted-foreground">
        <li>It works once, until {until}. It needs curl and systemd there.</li>
        <li>It downloads Cortex for that machine's CPU (x86-64 or ARM64) into /srv/cortex-agent and runs it as a node ([node] master = false) as cortex-agent-{ticket.node}, with its own web UI on port 8080.</li>
        <li>No modules to pick: the node detects them. Network when it has two or more Ethernet ports, Storage when it has a data disk beside its system disk, Containers when Docker is installed; each runs as its own unit.</li>
        <li>The machine makes its own keys; only their certificates come from this master. The master never logs in there.</li>
      </ul>
      <p className="text-sm" role="status">
        {modules === null
          ? `Waiting for ${ticket.node} to join...`
          : `${ticket.node} joined. Detected modules: ${modules.length > 0 ? modules.join(", ") : "none (core only)"}.`}
      </p>
    </section>
  )
}


// HOSTNAME is a valid machine name: lowercase letters, digits and dashes, up
// to 63 (the API checks it again).
const HOSTNAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

// RenameDialog renames the machine of an instance: its core runs hostnamectl,
// fixes the hosts file and avahi's <host>.local.
function RenameDialog({ target, busy, onCancel, onRename }: {
  target: { node: string; current: string } | null
  busy: boolean
  onCancel: () => void
  onRename: (hostname: string) => void
}) {
  const [name, setName] = useState(target?.current ?? "")
  const next = name.trim().toLowerCase()
  const valid = HOSTNAME.test(next)
  return (
    <Dialog open={target !== null} onOpenChange={(v) => !v && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Rename {target?.current}?</DialogTitle>
          <DialogDescription>
            The machine's hostname: its shell, sudo, this page and its .local name follow. Lowercase letters, digits and dashes, up to 63.
            {target?.node === "local" && " If you reach this page by its .local name, use its IP address afterwards."}
          </DialogDescription>
        </DialogHeader>
        <form id="rename-form" onSubmit={(e) => { e.preventDefault(); if (valid) onRename(next) }} className="flex flex-col gap-1">
          <Input aria-label="Hostname" value={name} onChange={(e) => setName(e.target.value)} className="font-mono text-xs" autoFocus />
          {!valid && name !== "" && <span className="text-xs text-danger" role="alert">Not a valid hostname: no spaces, letters, digits and dashes only.</span>}
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={onCancel}>Cancel</Button>
          <Button type="submit" form="rename-form" disabled={busy || !valid || next === target?.current.toLowerCase()}>
            {busy ? "Renaming..." : "Rename"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// LinkDialog adds a node: another machine joins with a one-time command it
// runs itself; a simulated node runs here as a systemd unit.
function LinkDialog({ open, onOpenChange, onLinked }: { open: boolean; onOpenChange: (v: boolean) => void; onLinked: (d: AgentsData) => void }) {
  const [where, setWhere] = useState<"join" | "sim">("join")
  const [sim, setSim] = useState<AgentLinkRequest>(EMPTY_SIM)
  const [join, setJoin] = useState<JoinRequest>(EMPTY_JOIN)
  const [ticket, setTicket] = useState<JoinTicket | null>(null)
  const [joined, setJoined] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState("")
  useEffect(() => {
    if (open) {
      setWhere("join")
      setSim(EMPTY_SIM)
      setJoin(EMPTY_JOIN)
      setTicket(null)
      setJoined(false)
      setErr("")
    }
  }, [open])
  const invalid = where === "join" ? joinError(join) : linkError(sim)
  const name = where === "join" ? join.name : sim.name
  const setName = (v: string) => (where === "join" ? setJoin({ ...join, name: v }) : setSim({ ...sim, name: v }))
  const submit = async () => {
    setBusy(true)
    setErr("")
    try {
      if (where === "join") {
        setTicket(await createJoin(join))
      } else {
        onLinked(await linkAgent(sim))
        onOpenChange(false)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const handleJoined = useCallback((d: AgentsData) => {
    setJoined(true)
    onLinked(d)
  }, [onLinked])
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add a node</DialogTitle>
          <DialogDescription>
            A node is another machine Cortex manages. It joins this master with a one-time command; they then talk over gRPC with mutual TLS, like the daemons on this host.
          </DialogDescription>
        </DialogHeader>
        {ticket ? (
          <JoinSteps ticket={ticket} onJoined={handleJoined} />
        ) : (
          <div className="flex flex-col gap-3">
            <FormField id="agent-where" label="Node">
              <div className="flex gap-2" role="radiogroup" id="agent-where">
                {(["join", "sim"] as const).map((w) => (
                  <Button key={w} type="button" size="sm" variant={where === w ? "default" : "outline"} role="radio" aria-checked={where === w}
                    onClick={() => setWhere(w)}>
                    {w === "join" ? "Another machine" : "Simulated, on this machine"}
                  </Button>
                ))}
              </div>
            </FormField>
            <FormField id="agent-name" label="Name" hint="Lowercase letters, digits and dashes, e.g. gateway.">
              <Input id="agent-name" value={name} onChange={(e) => setName(e.target.value)} />
            </FormField>
            {where === "join" ? (
              <>
                <FormField id="agent-port" label="Port" hint={`The master connects to port ${joinPorts(join)} on the machine; open it if a firewall runs there.`}>
                  <Input id="agent-port" type="number" value={join.port} onChange={(e) => setJoin({ ...join, port: Number(e.target.value) })} />
                </FormField>
              </>
            ) : (
              <>
                <p className="text-xs text-muted-foreground">
                  A network node on a fake host, as a systemd unit here. It never touches real interfaces or disks: use it to try the cluster.
                </p>
                <FormField id="agent-port" label="Port">
                  <Input id="agent-port" type="number" value={sim.port} onChange={(e) => setSim({ ...sim, port: Number(e.target.value) })} />
                </FormField>
              </>
            )}
            {(err || (invalid && name !== "")) && <p className="text-xs text-danger" role="alert">{err || invalid}</p>}
          </div>
        )}
        <DialogFooter>
          {ticket ? (
            <Button variant={joined ? "default" : "ghost"} onClick={() => onOpenChange(false)}>{joined ? "Done" : "Close"}</Button>
          ) : (
            <>
              <Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
              <Button disabled={busy || invalid !== ""} onClick={() => void submit()}>
                {where === "join" ? (busy ? "Creating..." : "Create join command") : busy ? "Adding..." : "Add simulated node"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// NodesPage is the master's view of the cluster: every host (node) with the
// Cortex daemons on it, their live pulse (polled every 5 s), and linking or
// unlinking a node on another host.
export function NodesPage() {
  const [error, setError] = useState("")
  const [linking, setLinking] = useState(false)
  const [unlinking, setUnlinking] = useState<Host | null>(null)
  const [updating, setUpdating] = useState<Host | null>(null)
  const [removing, setRemoving] = useState<{ node: string; m: NodeSummary } | null>(null)
  const [adding, setAdding] = useState<{ node: string; name: string; module: string } | null>(null)
  const [renaming, setRenaming] = useState<{ node: string; current: string } | null>(null)
  const [runs, setRuns] = useState<Record<string, UpdateRun>>({})
  const [busy, setBusy] = useState(false)
  // On a node's own web UI the page shows this instance and its master,
  // read only (GET /api/membership); on the master, the whole cluster.
  const me = useNode()
  const onNode = !!me && me.role !== "master"
  const cluster = useNodes()
  const [membership, setMembership] = useState<NodeSummary[]>([])
  useEffect(() => {
    if (!onNode) return
    const load = () => getMembership().then((m) => setMembership([m.self, ...(m.modules ?? []), ...(m.master ? [m.master] : [])])).catch(() => {})
    load()
    const t = setInterval(load, POLL_MS)
    return () => clearInterval(t)
  }, [onNode])
  const nodes = onNode ? membership : cluster.nodes
  const reload = cluster.reload
  const hosts = groupHosts(nodes)
  const coreOf = useCallback((node: string) => nodes.find((n) => n.name === node && !n.daemon), [nodes])
  const partsOf = useCallback((node: string) => nodes.filter((n) => n.node === node), [nodes])
  // Follow every update in flight: move it on from each fresh read of the
  // nodes, and read them faster while one restarts.
  const restarting = Object.values(runs).some((r) => r.phase === "restarting")
  useEffect(() => {
    setRuns((rs) => {
      let changed = false
      const next: Record<string, UpdateRun> = {}
      for (const [k, r] of Object.entries(rs)) {
        next[k] = advanceRun(r, coreOf(r.node), Date.now(), partsOf(r.node))
        changed = changed || next[k] !== r
      }
      return changed ? next : rs
    })
  }, [nodes, coreOf, partsOf])
  useEffect(() => {
    if (!restarting) return
    const t = setInterval(() => {
      reload()
      setRuns((rs) => {
        const next = { ...rs }
        for (const [k, r] of Object.entries(rs)) next[k] = advanceRun(r, coreOf(r.node), Date.now(), partsOf(r.node))
        return next
      })
    }, 2000)
    return () => clearInterval(t)
  }, [restarting, reload, coreOf, partsOf])
  const [sync, setSync] = useState<SyncStatus | null>(null)
  const [restoring, setRestoring] = useState<{ node: string; ds: DatasetSync[] } | null>(null)
  const [notice, setNotice] = useState("")
  const [powering, setPowering] = useState<{ h: Host; action: PowerAction } | null>(null)
  useEffect(() => {
    if (onNode) return // the master's copy of each daemon: master only
    const load = () => getSyncStatus().then(setSync).catch(() => {})
    load()
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [onNode])

  const doRestore = async () => {
    if (!restoring) return
    setBusy(true)
    try {
      let ns: NodeSync | null = null
      for (const d of restoring.ds) ns = await restoreDataset(restoring.node, d.name)
      const got = ns
      if (got) setSync((s) => (s ? { nodes: s.nodes.map((n) => (n.node === got.node ? got : n)) } : s))
      setNotice(restoring.ds.some((d) => d.module === "network")
        ? `Restored ${restoring.node}. Open Network and press Keep within 90 s, or the router goes back to what it had.`
        : `Restored ${restoring.node}.`)
      toast.success(`Restored ${restoring.node}`)
      setRestoring(null)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRestoring(null)
    } finally {
      setBusy(false)
    }
  }

  const doPower = async () => {
    if (!powering) return
    const { h, action } = powering
    setBusy(true)
    setError("")
    try {
      await powerInstance(h.self ? null : instanceName(h), action)
      const label = hostLabel(h)
      setNotice(action === "reboot"
        ? `${label} is restarting. It shows online again once it is back.`
        : `${label} is shutting down. Turning it back on needs its power button.`)
      toast.success(action === "reboot" ? `${label} is restarting` : `${label} is shutting down`)
      setPowering(null)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setPowering(null)
    } finally {
      setBusy(false)
    }
  }

  // The summary: machines, how many answer, the modules they serve and how
  // many instances wait for an update.
  const masters = hosts.filter((h) => h.members.some((m) => m.role === "master")).length
  const online = hosts.filter((h) => h.self || instanceTone(h).label !== "Offline").length
  const modules = hosts.flatMap((h) => h.members.filter((m) => serviceKind(m) !== "core"))
  const down = modules.filter((m) => m.state !== "online").length
  const drift = sync ? sync.nodes.filter((n) => !n.error && n.datasets.some((d) => d.state !== "in-sync")).length : 0
  const behind = hosts.filter((h) => h.members.some((m) => m.updateAvailable)).length

  const uninstall = unlinking?.members.find((m) => m.uninstall)?.uninstall ?? ""
  const doUnlink = async () => {
    if (!unlinking) return
    setBusy(true)
    try {
      await unlinkNode(instanceName(unlinking))
      toast.success(`Unlinked ${hostLabel(unlinking)}`)
      setUnlinking(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  // nodeKey is how the API names an instance: "local" for the master's own.
  const nodeKey = (h: Host) => (h.self ? "local" : instanceName(h))
  const hostLabel = (h: Host) => h.hostname || instanceName(h) || h.key

  const doRemove = async () => {
    if (!removing) return
    setBusy(true)
    setError("")
    try {
      await removeService(removing.node, removing.m.name)
      setNotice(`Removed ${removing.m.name}.`)
      setRemoving(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRemoving(null)
    } finally {
      setBusy(false)
    }
  }

  const doAdd = async () => {
    if (!adding) return
    setBusy(true)
    setError("")
    try {
      await addService(adding.node, adding.module)
      setNotice(`Added ${adding.module} to ${adding.name}. It shows online within a few seconds.`)
      setAdding(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setAdding(null)
    } finally {
      setBusy(false)
    }
  }

  const doRename = async (hostname: string) => {
    if (!renaming) return
    setBusy(true)
    setError("")
    try {
      await renameNode(renaming.node, hostname)
      setNotice(`Renamed ${renaming.current} to ${hostname}.`)
      setRenaming(null)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setRenaming(null)
    } finally {
      setBusy(false)
    }
  }

  const doRefreshSpecs = async (h: Host) => {
    setError("")
    try {
      await refreshSpecs(nodeKey(h))
      setNotice(`Read the specs of ${hostLabel(h)} again.`)
      reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const doUpdate = async () => {
    if (!updating) return
    const node = instanceName(updating)
    setUpdating(null)
    setError("")
    const put = (r: UpdateRun) => setRuns((rs) => ({ ...rs, [node]: r }))
    const run = startRun(node, coreOf(node), Date.now())
    put(run)
    try {
      const u = await updateNode(node)
      put({ ...run, phase: "restarting", programs: u.programs.map((p) => p.unit) })
      reload()
    } catch (e) {
      put({ ...run, phase: "failed", endedAt: Date.now(), error: e instanceof Error ? e.message : String(e) })
    }
  }

  return (
    <div className="flex flex-col gap-4">
      <div>
        {onNode ? (
          <p className="text-sm text-muted-foreground">
            This instance and the master it belongs to. The master adds, updates and unlinks instances: open its own web UI to change them.
          </p>
        ) : (
          <>
            <p className="text-sm text-muted-foreground">
              Each card is an instance: a machine running Cortex, what it is, and the modules it serves on top of the core every instance runs.
              An instance is added, updated and unlinked as a whole.
            </p>
            <HeaderActions>
              <ActionButton primary icon={PlusIcon} label="Add node" onClick={() => setLinking(true)} />
            </HeaderActions>
          </>
        )}
      </div>
      <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="nodes-summary">
        <FigureStrip>
          <Figure label="Instances" value={hosts.length} sub={`${masters} master, ${hosts.length - masters} node${hosts.length - masters === 1 ? "" : "s"}`} />
          <Figure label="Online" value={`${online} / ${hosts.length}`} sub={online === hosts.length ? "every machine answers" : `${hosts.length - online} not answering`}
            tone={online === hosts.length ? "ok" : "bad"} testId="nodes-online" />
          <Figure label="Services" value={modules.length} sub={down > 0 ? `${down} not answering` : drift > 0 ? `${drift} out of sync` : "all answering"}
            tone={down > 0 ? "bad" : drift > 0 ? "warn" : "ok"} testId="nodes-services" />
          <Figure label="Updates" value={behind} sub={behind > 0 ? "behind the master's build" : "all on the master's build"}
            tone={behind > 0 ? "warn" : "ok"} testId="nodes-updates" />
        </FigureStrip>
      </div>
      {error && <p className="text-sm text-danger" role="alert">{error}</p>}
      {notice && <p className="text-sm text-muted-foreground" role="status">{notice}</p>}
      <div className="grid gap-4 md:grid-cols-2">
        {hosts.map((h) => (
          <InstanceCard key={h.key} h={h} readOnly={onNode} run={runs[instanceName(h)]}
            onDismissRun={(n) => setRuns((rs) => { const next = { ...rs }; delete next[n]; return next })}
            onUnlink={setUnlinking} onUpdate={setUpdating}
            onRename={(host) => setRenaming({ node: nodeKey(host), current: hostLabel(host) })}
            onRefreshSpecs={(host) => void doRefreshSpecs(host)}
            onPower={(host, action) => setPowering({ h: host, action })}
            onRemove={(host, m) => setRemoving({ node: nodeKey(host), m })}
            onAdd={(host, module) => setAdding({ node: nodeKey(host), name: hostLabel(host), module })} sync={sync} onRestore={(node, ds) => setRestoring({ node, ds })} />
        ))}
      </div>
      <Dialog open={restoring !== null} onOpenChange={(v) => !v && setRestoring(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Restore {restoring?.node}?</DialogTitle>
            <DialogDescription>
              The master's copy replaces what {restoring?.node} holds now
              ({restoring?.ds.map((d) => `${d.name}: v${d.daemonVersion} -> v${d.copyVersion}`).join(", ")}).
              {restoring?.ds.some((d) => d.module === "network")
                ? " The router applies it at once and keeps it only when you press Keep on the Connections page within 90 s; otherwise it goes back."
                : " The backup run history on the service stays as it is."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRestoring(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doRestore()}>Restore</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={removing !== null} onOpenChange={(v) => !v && setRemoving(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Remove {removing?.m.name}?</DialogTitle>
            <DialogDescription>
              {removing?.node === "local"
                ? "Its unit stops and no longer starts at boot; it leaves the cluster. Add it back here at any time."
                : "The instance stops it and deletes its unit, certificates and data there; the rest of the instance keeps running. Add it back here at any time."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRemoving(null)}>Cancel</Button>
            <Button variant="destructive" disabled={busy} onClick={() => void doRemove()}>Remove</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={adding !== null} onOpenChange={(v) => !v && setAdding(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Add {adding?.module} to {adding?.name}?</DialogTitle>
            <DialogDescription>
              {adding?.node === "local"
                ? "Its unit starts and starts again at boot; it rejoins the cluster."
                : "The instance makes the daemon's key, this master signs its certificate, and the instance downloads its program, checks it and starts it."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setAdding(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doAdd()}>{busy ? "Adding..." : "Add"}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={updating !== null} onOpenChange={(v) => !v && setUpdating(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Update {updating && instanceName(updating)}?</DialogTitle>
            <DialogDescription>
              The instance downloads this master's build of every program it runs
              ({updating?.members.map((m) => SERVICE[serviceKind(m)].label.toLowerCase()).join(", ")}), checks each one,
              and restarts. Its certificates, settings and data stay as they are. It is offline for a few seconds.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setUpdating(null)}>Cancel</Button>
            <Button disabled={busy} onClick={() => void doUpdate()}>{busy ? "Updating..." : "Update"}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <RenameDialog key={renaming?.node ?? ""} target={renaming} busy={busy} onCancel={() => setRenaming(null)} onRename={(n) => void doRename(n)} />
      <LinkDialog open={linking} onOpenChange={setLinking} onLinked={() => reload()} />
      <PowerDialog target={powering} busy={busy} onNode={onNode} hostLabel={hostLabel}
        onCancel={() => setPowering(null)} onConfirm={() => void doPower()} />
      <Dialog open={unlinking !== null} onOpenChange={(v) => !v && setUnlinking(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Unlink {unlinking && instanceName(unlinking)}?</DialogTitle>
            <DialogDescription>
              The whole instance goes, with every service on it ({unlinking?.members.map((m) => SERVICE[serviceKind(m)].label.toLowerCase()).join(", ")}).{" "}
              {uninstall
                ? "Cortex forgets them and deletes their certificates. The machine joined by itself, so they keep running there until removed."
                : "Cortex stops them on their host and forgets them; their certificates are deleted."}{" "}
              What they served is no longer managed from here until another instance serves it.
            </DialogDescription>
          </DialogHeader>
          {uninstall && (
            <div className="flex flex-col gap-1">
              <p className="text-xs">To remove the instance from that machine, run there:</p>
              <CommandBlock command={uninstall} label="uninstall command" />
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setUnlinking(null)}>Cancel</Button>
            <Button variant="destructive" disabled={busy} onClick={() => void doUnlink()}>Unlink</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
