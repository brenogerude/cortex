import { keepNetwork } from "@/lib/keep-network"
import { track } from "@/lib/pending"
import { storeTheme } from "./theme"
import type {
  AccountChange, AccountsData, NewAccount, NewGroup, SSHAccess,
  JoinRequest,
  JoinTicket,
  NodeUpdate,
  DhcpReservation,
  AgentLinkRequest, AgentsData, ModulesData, NodeSync, SyncStatus, NodeInfo, Membership, NodesData, ResourceSnapshot, State, Share, SharesData,
  SmbGlobal, SmbStatus,
  DisksData,
  PoolCandidates, PoolResult, CreatePoolRequest, AddPoolDeviceRequest, DeletePoolRequest,
  DiskPowerRequest, DiskPowerResult, PowerRequest,
  StorageResult, Leftovers, LeftoverCompare, SnapshotBrowse, ScrubSchedule, ScrubSchedules, MountCandidates, MountRequest,
  SnapshotPolicies, SnapshotPolicy, SnapshotPathInfo, PoolSubvolumes, PoolDevices, PoolDeviceRequest, PoolBalance, BalanceRequest,
  ContainersData, ContainerDetail, ContainerSecret, ContainerUsage, ContainerSize, ContainerActivity, ContainerLogs,
  ContainerPlaces, ContainerFolder, ContainerText, ContainerTextEdit, ContainerFileVersions, ContainerFileOutcome, ContainerFileChange,
  TerminalMessage, StackCheck, StackDraft, StackFiles, StackHistory, StackJob, StackJobFrame, StackRemoval, StackVersion, StackProposal, StackProposals, PortainerLogin,
  ServiceTuning, StackTuning, StackUpdate, ContainerImages, ContainerNetworkDraft, ContainerNetworks, ContainerRegistries, ContainerVolumes, ContainerVolumeSizes, RegistryLogin,
  ContainerFolders, Move, MoveCheck, MovePlan, MovePointers, Moves, MoveSizes, MoveSource,
  HealthFrame, HealthThresholds, KillResult,
  ServicesData, ServiceDetail, ServiceSpec, ServiceAction,
  SchedulerData, CronJobRequest,
  BackupData, BackupJobRequest, BackupLogLine, BackupRun, BrowseData, RestoreRequest,
  DepsData, DepsDismissRequest, DepsInstallRequest, DepsUninstallRequest,
  DnsServer, DnsServers,
  KernelCatalog,
  KernelData, KernelDriver, KernelFlagRequest, KernelOptionRequest, KernelTrialRequest,
  AutoSettings, UpdatesData, UpdatesHold, UpdatesPreview, UpdatesRequest,
  FirewallConfig, FirewallData, GatewayData, IfaceConfig, LanConfig, MdnsRequest, PoliciesRequest, VpnRequest,
} from "./types"

// Transport: fetch for actions, EventSource for live card + telemetry push. The
// API owns all data (mock or real); the client never fabricates state.

// The node the control panel's content is about (its node selector). Every
// request names it in X-Cortex-Node; the master forwards node-scoped paths
// to that agent and answers its own paths (agents, modules) itself. null is
// the master's own node.
let targetNode: string | null = null
export function setTargetNode(name: string | null) {
  targetNode = name === "local" ? null : name
}

// The same machine's core, which keeps its accounts: a page of another module
// (File Sharing) reads them too, and modules do not serve them.
let coreNode: string | null = null
export function setCoreNode(name: string | null) {
  coreNode = name === "local" ? null : name
}

// getTargetNode is that machine's name, null for the one that serves the page.
export const getTargetNode = () => targetNode

// One app-wide listener for "the session is gone". A 401 from any call but
// the login itself means the cookie expired or was revoked (sign out
// everywhere), so the UI drops to the login screen instead of failing per card.
let unauthorized: (() => void) | null = null
export function onUnauthorized(cb: () => void): () => void {
  unauthorized = cb
  return () => {
    if (unauthorized === cb) unauthorized = null
  }
}

// fetch, shadowed: the same call with the node header added, and a 401 reported
// to the onUnauthorized listener.
// Every request is offered to lib/pending, which ties it to the button the
// user just clicked (spinner, fallback toast).
async function fetch(input: string, init?: RequestInit): Promise<Response> {
  let headers = init?.headers
  const node = input.startsWith("/api/accounts") ? coreNode : targetNode
  if (node) {
    const h = new Headers(init?.headers)
    h.set("X-Cortex-Node", node)
    headers = h
  }
  const res = await track(init?.method ?? "GET", input, globalThis.fetch(input, headers === init?.headers ? init : { ...init, headers }))
  if (res.status === 401 && input !== "/api/login") unauthorized?.()
  return res
}

// streamUrl names the node in the query (an EventSource cannot set headers).
function streamUrl(path: string): string {
  return targetNode ? `${path}${path.includes("?") ? "&" : "?"}node=${encodeURIComponent(targetNode)}` : path
}
async function json<T>(res: Response, label: string): Promise<T> {
  if (!res.ok) throw new Error(`${label}: ${res.status}`)
  return (await res.json()) as T
}

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  return fetch(path, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
}

export async function getState(): Promise<State | null> {
  const res = await fetch("/api/state")
  if (res.status === 401) return null
  return json<State>(res, "state")
}

// AuthError: the server refused the credentials. It does not say why.
export class AuthError extends Error {
  constructor() {
    super("invalid username or password")
    this.name = "AuthError"
  }
}

// RateLimitError: too many failed attempts; retryAfter is in seconds.
export class RateLimitError extends Error {
  readonly retryAfter: number
  constructor(retryAfter: number) {
    super("too many attempts")
    this.name = "RateLimitError"
    this.retryAfter = retryAfter
  }
}

// retryAfterOf reads the wait from the body, falling back to the Retry-After
// header, and never returns less than one second.
async function retryAfterOf(res: Response): Promise<number> {
  let secs = Number.NaN
  try {
    const body = (await res.json()) as { retryAfter?: unknown }
    secs = Number(body.retryAfter)
  } catch {
    // no JSON body; use the header
  }
  if (!Number.isFinite(secs)) secs = Number(res.headers.get("Retry-After"))
  return Number.isFinite(secs) && secs > 0 ? Math.ceil(secs) : 1
}

// remember asks the server for a 30-day persistent cookie; otherwise the
// cookie ends with the browser session. The session itself is an HttpOnly
// cookie: the UI only ever learns the user name.
export async function login(user: string, pass: string, remember: boolean): Promise<{ user: string }> {
  const res = await send("POST", "/api/login", { user, pass, remember })
  if (res.status === 429) throw new RateLimitError(await retryAfterOf(res))
  if (res.status === 401) throw new AuthError()
  return json<{ user: string }>(res, "login")
}

// me names the signed-in user; null when there is no session.
export async function me(): Promise<{ user: string } | null> {
  const res = await fetch("/api/me")
  if (res.status === 401) return null
  return json<{ user: string }>(res, "me")
}

// logout revokes the session server-side (that response also expires the
// HttpOnly cookie, which script cannot touch), then clears everything this
// origin keeps client-side. Storage is cleared even when the request fails, so
// signing out on a dead network still leaves nothing behind in the browser.
// all signs out every session of every user (needs a live session).
export async function logout(all = false): Promise<void> {
  try {
    await send("POST", all ? "/api/logout?all=1" : "/api/logout")
  } finally {
    try {
      localStorage.clear()
      sessionStorage.clear()
      storeTheme() // a preference of this browser, not of who signed in
    } catch {
      // storage can be blocked (private mode); nothing to clear then
    }
  }
}

export async function refresh(): Promise<void> {
  await send("POST", "/api/refresh")
}

// One multiplexed EventSource. The server emits a named event per dataset; card
// events carry a CardSlot and are merged into a client-side State so existing
// State consumers keep working. This is the only EventSource in the app.
export type EventHandlers = {
  onState?: (s: State) => void
  onTelemetry?: (s: ResourceSnapshot) => void
  onModules?: (m: ModulesData) => void
}

const CARD_IDS = ["drives", "filesystems", "scrub", "snapshots", "mounts", "disks"] as const

export function subscribeEvents(
  h: EventHandlers,
  onUnauthorized: () => void,
): () => void {
  const es = new EventSource("/api/events")
  const state: State = { cards: {} }

  const parse = <T>(e: Event): T | undefined => {
    try { return JSON.parse((e as MessageEvent).data) as T } catch { return undefined }
  }

  if (h.onTelemetry) {
    es.addEventListener("telemetry", (e) => {
      const s = parse<ResourceSnapshot>(e)
      if (s) h.onTelemetry!(s)
    })
  }
  if (h.onModules) {
    es.addEventListener("modules", (e) => {
      const m = parse<ModulesData>(e)
      if (m) h.onModules!(m)
    })
  }
  if (h.onState) {
    for (const id of CARD_IDS) {
      es.addEventListener(id, (e) => {
        const slot = parse<State["cards"][string]>(e)
        if (!slot) return
        state.cards = { ...state.cards, [id]: slot }
        h.onState!({ cards: { ...state.cards } })
      })
    }
  }
  es.onerror = () => {
    if (es.readyState === EventSource.CLOSED) onUnauthorized()
  }
  return () => es.close()
}

// --- Node (role and capability bindings) ---
export async function getNode(): Promise<NodeInfo> {
  return json<NodeInfo>(await fetch("/api/node"), "node")
}

// --- Nodes (the master's own and every agent) ---
export async function getNodes(): Promise<NodesData> {
  return json<NodesData>(await fetch("/api/nodes"), "nodes")
}

// getMembership reads, on a node's own web UI, this instance and the master
// it belongs to (GET /api/membership; a master does not serve it).
export async function getMembership(): Promise<Membership> {
  return json<Membership>(await fetch("/api/membership"), "membership")
}

// getNodeState reads a node's cards (GET /api/state forwarded to it): the
// live SSE stream carries only the master's own.
export async function getNodeState(name: string): Promise<State> {
  const res = await globalThis.fetch("/api/state", { headers: { "X-Cortex-Node": name } })
  return json<State>(res, `state of ${name}`)
}

// getGatewayOf and getFirewallOf read one node's router (the topology reads
// every router at once, whatever the selector shows).
export async function getGatewayOf(name: string): Promise<GatewayData> {
  const res = await globalThis.fetch("/api/gateway", { headers: { "X-Cortex-Node": name } })
  const b = (await res.json().catch(() => ({}))) as { gateway?: GatewayData; error?: string }
  if (!res.ok || !b.gateway) throw new Error(b.error ?? `gateway of ${name}: ${res.status}`)
  return b.gateway
}
export async function getFirewallOf(name: string): Promise<FirewallData> {
  const res = await globalThis.fetch("/api/gateway/firewall", { headers: { "X-Cortex-Node": name } })
  const b = (await res.json().catch(() => ({}))) as { firewall?: FirewallData; error?: string }
  if (!res.ok || !b.firewall) throw new Error(b.error ?? `firewall of ${name}: ${res.status}`)
  return withLists(b.firewall)
}

// --- Agents (master only) ---
async function agentsCall(method: string, path: string, body?: unknown): Promise<AgentsData> {
  const res = await send(method, path, body)
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `${method} ${path}: ${res.status}`)
  }
  return (await res.json()) as AgentsData
}
export const getAgents = () => agentsCall("GET", "/api/agents")
export const linkAgent = (r: AgentLinkRequest) => agentsCall("POST", "/api/agents", r)
// unlinkNode unlinks a whole instance: its core and every module daemon of it.
export const unlinkNode = (node: string) => agentsCall("DELETE", `/api/nodes/${encodeURIComponent(node)}`)

// removeService takes one module daemon out of an instance (node "local":
// the master's own host); addService adds a module to it.
export const removeService = (node: string, name: string) =>
  agentsCall("DELETE", `/api/nodes/${encodeURIComponent(node)}/services/${encodeURIComponent(name)}`)
export const addService = (node: string, module: string) =>
  agentsCall("POST", `/api/nodes/${encodeURIComponent(node)}/services`, { module })
// renameNode renames the machine of an instance ("local": the master's own):
// hostnamectl, the hosts file and avahi's <host>.local, done by its core.
export const renameNode = (node: string, hostname: string) =>
  agentsCall("PUT", `/api/nodes/${encodeURIComponent(node)}/hostname`, { hostname })
// refreshSpecs reads an instance's specs again (they are read once and kept,
// on the machine and on this master).
export const refreshSpecs = (node: string) => agentsCall("POST", `/api/nodes/${encodeURIComponent(node)}/specs`)

export type PowerAction = "reboot" | "poweroff"
// powerInstance restarts or shuts down the machine of an instance: node null
// is the one serving this page (POST /api/power, a master or a node alike),
// a name asks the master to have that node do it. Resolves once accepted;
// the machine goes down a moment later.
export async function powerInstance(node: string | null, action: PowerAction): Promise<void> {
  const path = node === null ? "/api/power" : `/api/nodes/${encodeURIComponent(node)}/power`
  const res = await send("POST", path, { action } satisfies PowerRequest)
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `POST ${path}: ${res.status}`)
  }
}

// updateNode reinstalls a joined instance's programs from this master over the
// channel it already has, then restarts its units (core and modules).
export async function updateNode(node: string): Promise<NodeUpdate> {
  const res = await send("POST", `/api/nodes/${encodeURIComponent(node)}/update`)
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `update ${node}: ${res.status}`)
  }
  return (await res.json()) as NodeUpdate
}

// A machine joins by itself: the master hands out a one-time command.
export async function createJoin(r: JoinRequest): Promise<JoinTicket> {
  const res = await send("POST", "/api/agents/join", r)
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `join command: ${res.status}`)
  }
  return (await res.json()) as JoinTicket
}

// --- Reconciliation (master only): each daemon's state against the
// master's copy, and restoring that copy ---
export async function getSyncStatus(): Promise<SyncStatus> {
  return json<SyncStatus>(await fetch("/api/sync-status"), "sync status")
}

export async function restoreDataset(node: string, dataset: string): Promise<NodeSync> {
  const res = await send("POST", `/api/nodes/${encodeURIComponent(node)}/restore/${encodeURIComponent(dataset)}`)
  const b = (await res.json().catch(() => ({}))) as NodeSync & { error?: string }
  if (!res.ok) throw new Error(b.error ?? `restore ${dataset}: ${res.status}`)
  return b
}

// --- Disk registry ---
// Errors carry the server's validation message when it sent one, so a dialog
// can show "alias is already used" instead of a bare status code.
async function disksCall(method: string, path: string, body?: unknown): Promise<DisksData> {
  const res = await send(method, path, body)
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `${method} ${path}: ${res.status}`)
  }
  return (await res.json()) as DisksData
}
export async function updateDisk(id: string, patch: {
  alias?: string; notes?: string; tags?: string[]; bayNo?: number; power?: "always-on" | "spindown" | "manual"; idleMin?: number
  resetLinkErrors?: boolean; cmdTimeout?: number
}): Promise<DisksData> {
  return disksCall("PATCH", `/api/disks/${encodeURIComponent(id)}`, patch)
}
// forgetDisk drops a detached disk from the registry. The server refuses an
// attached one, so a disk plugged back in mid-click is never lost.
export async function forgetDisk(id: string): Promise<DisksData> {
  return disksCall("DELETE", `/api/disks/${encodeURIComponent(id)}`)
}
// setSataCap caps a Seagate drive's SATA link speed (confirm = disk alias).
// markKernelSeen marks every kernel event so far as seen: they stay listed
// but no longer flag a disk.
export async function markKernelSeen(): Promise<DisksData> {
  return disksCall("POST", "/api/kernel-events/seen")
}
export async function setSataCap(id: string, req: { limit: string; confirm: string }): Promise<DisksData> {
  return disksCall("POST", `/api/disks/${encodeURIComponent(id)}/sata-speed`, req)
}
// setBridgeMode keeps a USB bridge model in the kernel's default mode or
// forces usb-storage (no UAS); Cortex stores it and re-applies it.
export async function setBridgeMode(id: string, mode: "auto" | "usb-storage"): Promise<DisksData> {
  return disksCall("PUT", `/api/usb-bridges/${encodeURIComponent(id)}`, { mode })
}
export async function locateDisk(id: string): Promise<number> {
  const res = await send("POST", `/api/disks/${encodeURIComponent(id)}/locate`)
  if (res.status === 409) throw new Error("Locate is already running for this disk")
  if (!res.ok) throw new Error(`locate: ${res.status}`)
  return ((await res.json()) as { seconds: number }).seconds
}

// --- Disk power ---

// DiskPowerError carries the result of a refused or failed power action: a
// pool-guard refusal (409) lists the pools and the name to type.
export class DiskPowerError extends Error {
  result: DiskPowerResult
  status: number
  constructor(message: string, result: DiskPowerResult, status: number) {
    super(message)
    this.result = result
    this.status = status
  }
}

async function powerCall(path: string, req: DiskPowerRequest): Promise<DiskPowerResult> {
  const res = await send("POST", path, req)
  const data = (await res.json().catch(() => ({}))) as { result?: DiskPowerResult; error?: string }
  if (res.ok && data.result) return data.result
  if (data.result) throw new DiskPowerError(data.error || `power: ${res.status}`, data.result, res.status)
  throw new Error(data.error || `power: ${res.status}`)
}
export async function powerDisk(id: string, req: DiskPowerRequest): Promise<DiskPowerResult> {
  return powerCall(`/api/disks/${encodeURIComponent(id)}/power`, req)
}
export async function powerBays(req: DiskPowerRequest): Promise<DiskPowerResult> {
  return powerCall("/api/bays/power", req)
}

// --- Pools ---

// PoolRunError is a real run that stopped at a failed step; it carries the
// steps so the dialog can show which command failed and what it printed.
export class PoolRunError extends Error {
  result: PoolResult
  constructor(result: PoolResult) {
    super(result.error)
    this.result = result
  }
}

async function poolCall(method: string, path: string, body?: unknown): Promise<PoolResult> {
  const res = await send(method, path, body)
  const data = (await res.json().catch(() => ({}))) as Partial<PoolResult> & { error?: string }
  if (res.ok) return data as PoolResult
  if (Array.isArray(data.steps)) throw new PoolRunError(data as PoolResult)
  throw new Error(data.error || `${method} ${path}: ${res.status}`)
}
// --- Pool members ---
const devPath = (uuid: string, tail = "") => `/api/pools/${encodeURIComponent(uuid)}/devices${tail}`
export async function poolDevices(uuid: string): Promise<PoolDevices> {
  const res = await send("GET", devPath(uuid))
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `devices: ${res.status}`)
  return data as PoolDevices
}
export const removePoolDevice = (uuid: string, req: PoolDeviceRequest) => poolCall("POST", devPath(uuid, "/remove"), req)
export const replacePoolDevice = (uuid: string, req: PoolDeviceRequest) => poolCall("POST", devPath(uuid, "/replace"), req)
export const growPoolDevice = (uuid: string, devId: number) => poolCall("POST", devPath(uuid, "/grow"), { devId })
export const resetPoolDeviceErrors = (uuid: string, devId: number) => poolCall("POST", devPath(uuid, "/reset-errors"), { devId })
export const cancelPoolReplace = (uuid: string) => poolCall("POST", `/api/pools/${encodeURIComponent(uuid)}/replace/cancel`)

// --- Pool balance ---
const balPath = (uuid: string, tail = "") => `/api/pools/${encodeURIComponent(uuid)}/balance${tail}`
export async function poolBalance(uuid: string): Promise<PoolBalance> {
  const res = await send("GET", balPath(uuid))
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `balance: ${res.status}`)
  return data as PoolBalance
}
export const startPoolBalance = (uuid: string, req: BalanceRequest) => poolCall("POST", balPath(uuid), req)
export const controlPoolBalance = (uuid: string, action: "pause" | "resume" | "cancel") => poolCall("POST", balPath(uuid, `/${action}`))

// --- Pool subvolumes ---
const subvolPath = (uuid: string, tail = "") => `/api/pools/${encodeURIComponent(uuid)}/subvolumes${tail}`
export async function poolSubvolumes(uuid: string): Promise<PoolSubvolumes> {
  const res = await send("GET", subvolPath(uuid))
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `subvolumes: ${res.status}`)
  return data as PoolSubvolumes
}
export const createSubvolume = (uuid: string, rel: string) => poolCall("POST", subvolPath(uuid), { rel })
export const snapshotSubvolume = (uuid: string, rel: string, target: string, readOnly: boolean) =>
  poolCall("POST", subvolPath(uuid, "/snapshot"), { rel, target, readOnly })
export const setSubvolumeReadOnly = (uuid: string, rel: string, readOnly: boolean) =>
  poolCall("POST", subvolPath(uuid, "/readonly"), { rel, readOnly })
export const deleteSubvolume = (uuid: string, rel: string, confirm: string) =>
  poolCall("POST", subvolPath(uuid, "/delete"), { rel, confirm })

export async function poolCandidates(): Promise<PoolCandidates> {
  const res = await send("GET", "/api/pools/candidates")
  if (!res.ok) {
    const msg = await res.json().then((b: { error?: string }) => b.error).catch(() => undefined)
    throw new Error(msg ?? `pool candidates: ${res.status}`)
  }
  return (await res.json()) as PoolCandidates
}
export async function createPool(req: CreatePoolRequest): Promise<PoolResult> {
  return poolCall("POST", "/api/pools", req)
}
export async function addPoolDevice(uuid: string, req: AddPoolDeviceRequest): Promise<PoolResult> {
  return poolCall("POST", `/api/pools/${encodeURIComponent(uuid)}/devices`, req)
}
export async function deletePool(uuid: string, req: DeletePoolRequest): Promise<PoolResult> {
  return poolCall("DELETE", `/api/pools/${encodeURIComponent(uuid)}`, req)
}
// mountPool mounts an unmounted pool. recover moves files written into the
// empty mount point while the pool was missing into the pool; without it the
// server refuses (409) when such files exist.
export async function mountPool(uuid: string, recover = false): Promise<PoolResult> {
  return poolCall("POST", `/api/pools/${encodeURIComponent(uuid)}/mount`, recover ? { recover: true } : undefined)
}
// getPoolLocks lists the pools whose mount point lock is on, by UUID.
export async function getPoolLocks(): Promise<Record<string, boolean>> {
  const res = await send("GET", "/api/pools/locks")
  if (!res.ok) throw new Error(`pool locks: ${res.status}`)
  const b = (await res.json()) as { locked?: Record<string, boolean> | null }
  return b.locked ?? {}
}
// setPoolLock turns a pool's mount point lock on or off; it applies at once.
export async function setPoolLock(uuid: string, enabled: boolean): Promise<PoolResult> {
  return poolCall("PUT", `/api/pools/${encodeURIComponent(uuid)}/lock`, { enabled })
}
// fixBootMount sets the pool's /etc/fstab options to Cortex's standard.
export async function fixBootMount(uuid: string): Promise<PoolResult> {
  return poolCall("POST", `/api/pools/${encodeURIComponent(uuid)}/fix-boot-mount`)
}

// --- Storage: scrub and mounts ---

// StorageRunError is an action that ran and stopped at a failed step.
export class StorageRunError extends Error {
  result: StorageResult
  constructor(result: StorageResult) {
    super(result.error)
    this.result = result
  }
}

async function storageCall(method: string, path: string, body?: unknown): Promise<StorageResult> {
  const res = await send(method, path, body)
  const data = (await res.json().catch(() => ({}))) as Partial<StorageResult>
  if (res.ok) return data as StorageResult
  if (res.status === 500 && Array.isArray(data.steps) && data.steps.length) throw new StorageRunError(data as StorageResult)
  throw new Error(data.error || `${method} ${path}: ${res.status}`)
}
async function readJSON<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await send(method, path, body)
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error((data as { error?: string }).error || `${method} ${path}: ${res.status}`)
  return data as T
}
export const scrubSchedules = () => readJSON<ScrubSchedules>("GET", "/api/scrub/schedules")
export const setScrubSchedule = (sc: ScrubSchedule) => readJSON<ScrubSchedules>("PUT", "/api/scrub/schedules", sc)
export const scrubAction = (mount: string, action: "start" | "cancel" | "resume") =>
  storageCall("POST", "/api/scrub", { mount, action })
// --- Storage: snapshot policies ---
export const snapshotPolicies = () => readJSON<SnapshotPolicies>("GET", "/api/snapshots/policies")
export const saveSnapshotPolicy = (p: SnapshotPolicy) => readJSON<SnapshotPolicies>("PUT", "/api/snapshots/policies", p)
export const deleteSnapshotPolicy = (id: string, removeSnapshots: boolean) =>
  storageCall("POST", "/api/snapshots/policies/delete", { id, removeSnapshots })
export const runSnapshotPolicy = (id: string) => storageCall("POST", "/api/snapshots/run", { id })
export const snapshotPathInfo = (path: string) =>
  readJSON<SnapshotPathInfo>("GET", `/api/snapshots/path?path=${encodeURIComponent(path)}`)
export const convertToSubvolume = (path: string) => storageCall("POST", "/api/snapshots/convert", { path })
// Snapshots as a file history: list a folder in one, download from it (a
// file as is, a folder as .tar.gz) and restore into the live subvolume.
export const browseSnapshot = (snapshot: string, path: string) =>
  readJSON<SnapshotBrowse>("GET", `/api/snapshots/browse?snapshot=${encodeURIComponent(snapshot)}&path=${encodeURIComponent(path)}`)
export const restoreSnapshot = (snapshot: string, path: string, mode: "copy" | "replace") =>
  storageCall("POST", "/api/snapshots/restore", { snapshot, path, mode })
// snapshotDownloadUrl is a plain link (a .../stream path, relayed chunk by
// chunk to the node); the node goes in the query, as a link sends no header.
export function snapshotDownloadUrl(snapshot: string, path: string): string {
  const q = `snapshot=${encodeURIComponent(snapshot)}&path=${encodeURIComponent(path)}`
  return `/api/snapshots/download/stream?${q}${targetNode ? `&node=${encodeURIComponent(targetNode)}` : ""}`
}
// The originals conversions keep aside as <name>.before-subvolume.
export const leftovers = (mount: string) =>
  readJSON<Leftovers>("GET", `/api/snapshots/leftovers?mount=${encodeURIComponent(mount)}`)
export const compareLeftover = (path: string) =>
  readJSON<LeftoverCompare>("GET", `/api/snapshots/leftovers/compare?path=${encodeURIComponent(path)}`)
export const removeLeftover = (path: string, confirm: string) =>
  storageCall("POST", "/api/snapshots/leftovers/remove", { path, confirm })
export const mountCandidates = () => readJSON<MountCandidates>("GET", "/api/mounts/candidates")
export const mountDevice = (req: MountRequest) => storageCall("POST", "/api/mounts/mount", req)
export const unmountPath = (path: string, confirm = "") => storageCall("POST", "/api/mounts/unmount", { path, confirm })
export const remountPath = (path: string) => storageCall("POST", "/api/mounts/remount", { path })
export const removeMount = (path: string) => storageCall("POST", "/api/mounts/remove", { path })

// --- Shared folders (smb.conf share sections) ---
// Like SMB, every answer carries the current list so a failed save still
// shows what the server holds. SharesError keeps it for the caller.
export class SharesError extends Error {
  readonly data?: SharesData
  constructor(message: string, data?: SharesData) {
    super(message)
    this.data = data
  }
}
async function sharesCall(method: string, path: string, body?: unknown): Promise<SharesData> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { shares?: SharesData; error?: string }
  if (!res.ok || !b.shares) throw new SharesError(b.error ?? `${method} ${path}: ${res.status}`, b.shares)
  return b.shares
}
export async function getShares(): Promise<SharesData> {
  return sharesCall("GET", "/api/shares")
}
// saveShare creates a share (old omitted) or replaces share old, renaming it
// when share.name differs.
export async function saveShare(share: Share, old?: string): Promise<SharesData> {
  return old ? sharesCall("PUT", `/api/shares/${encodeURIComponent(old)}`, share) : sharesCall("POST", "/api/shares", share)
}
export async function deleteShare(name: string): Promise<SharesData> {
  return sharesCall("DELETE", `/api/shares/${encodeURIComponent(name)}`)
}

// --- SMB (live Samba) ---
// Every SMB answer carries the current status, failed or not, so the page
// always shows what the host really runs. SmbError keeps it for the caller.
export class SmbError extends Error {
  readonly status?: SmbStatus
  constructor(message: string, status?: SmbStatus) {
    super(message)
    this.status = status
  }
}
async function smbCall(method: string, path: string, body?: unknown): Promise<SmbStatus> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { status?: SmbStatus; error?: string }
  if (!res.ok || !b.status) throw new SmbError(b.error ?? `${method} ${path}: ${res.status}`, b.status)
  return b.status
}
export async function getSmb(): Promise<SmbStatus> {
  return smbCall("GET", "/api/smb")
}
export async function setSmbGlobal(g: SmbGlobal): Promise<SmbStatus> {
  return smbCall("PUT", "/api/smb/global", g)
}
export type SmbAction = "start" | "stop" | "restart" | "enable" | "disable"
export type SmbDaemon = "smbd" | "nmbd"
export async function smbService(unit: SmbDaemon, action: SmbAction): Promise<SmbStatus> {
  return smbCall("POST", "/api/smb/service", { unit, action })
}

// --- System Health ---
// The System Health page has its own stream, separate from /api/events: it is
// opened when the page mounts and closed when it unmounts, so the full process
// table only flows while someone is looking at it.
export interface HealthStreamHandlers {
  onFrame: (f: HealthFrame) => void
  onOpen?: () => void
  onError?: () => void
}
// node names the instance to stream from: undefined follows the picked
// target (System Health), null is this instance, a name is that node.
export function openHealthStream(h: HealthStreamHandlers, node?: string | null): () => void {
  const path = "/api/health/stream"
  const url = node === undefined ? streamUrl(path) : node ? `${path}?node=${encodeURIComponent(node)}` : path
  const es = new EventSource(url)
  es.addEventListener("health", (e) => {
    try {
      h.onFrame(JSON.parse((e as MessageEvent).data) as HealthFrame)
    } catch {
      // a malformed frame is skipped; the next one replaces it
    }
  })
  es.onopen = () => h.onOpen?.()
  es.onerror = () => h.onError?.()
  return () => es.close()
}

// errorOf reads the API's {error} body, falling back to the status line.
async function errorOf(res: Response, label: string): Promise<Error> {
  const b = (await res.json().catch(() => ({}))) as { error?: string }
  return new Error(b.error ?? `${label}: ${res.status}`)
}

export async function saveThresholds(th: HealthThresholds): Promise<HealthThresholds> {
  const res = await send("PUT", "/api/health/thresholds", th)
  if (!res.ok) throw await errorOf(res, "save thresholds")
  return (await res.json()) as HealthThresholds
}
export async function killProcess(pid: number, signal: "TERM" | "KILL"): Promise<KillResult> {
  const res = await send("POST", `/api/processes/${pid}/kill`, { signal })
  if (!res.ok) throw await errorOf(res, `kill ${pid}`)
  return (await res.json()) as KillResult
}

// --- Services (systemd) ---
// Every answer carries the fresh unit list, failures included, so the page
// always shows the real state. ServicesError keeps that list for the caller.
export class ServicesError extends Error {
  readonly data?: ServicesData
  constructor(message: string, data?: ServicesData) {
    super(message)
    this.data = data
  }
}
async function servicesCall(method: string, path: string, body?: unknown): Promise<ServicesData> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { services?: ServicesData; error?: string }
  if (!res.ok || !b.services) throw new ServicesError(b.error ?? `${method} ${path}: ${res.status}`, b.services)
  return b.services
}
export async function getServices(): Promise<ServicesData> {
  return servicesCall("GET", "/api/services")
}
export async function serviceAction(name: string, action: ServiceAction): Promise<ServicesData> {
  return servicesCall("POST", `/api/services/${encodeURIComponent(name)}/action`, { action })
}
export async function createService(spec: ServiceSpec): Promise<ServicesData> {
  return servicesCall("POST", "/api/services", spec)
}
export async function deleteService(name: string): Promise<ServicesData> {
  return servicesCall("DELETE", `/api/services/${encodeURIComponent(name)}`)
}
export async function getServiceDetail(name: string): Promise<ServiceDetail> {
  const res = await fetch(`/api/services/${encodeURIComponent(name)}`)
  if (!res.ok) throw await errorOf(res, `service ${name}`)
  return (await res.json()) as ServiceDetail
}

// --- Users and groups ---
// As above: every answer carries the fresh accounts.
export class AccountsError extends Error {
  readonly data?: AccountsData
  constructor(message: string, data?: AccountsData) {
    super(message)
    this.data = data
  }
}
async function accountsCall(method: string, path: string, body?: unknown): Promise<AccountsData> {
  const res = await send(method, `/api/accounts${path}`, body)
  const b = (await res.json().catch(() => ({}))) as { accounts?: AccountsData; error?: string }
  if (!res.ok || !b.accounts) throw new AccountsError(b.error ?? `${method} /api/accounts${path}: ${res.status}`, b.accounts)
  return b.accounts
}
const userPath = (name: string, rest = "") => `/users/${encodeURIComponent(name)}${rest}`
export const getAccounts = () => accountsCall("GET", "")
export const createUser = (u: NewAccount) => accountsCall("POST", "/users", u)
export const changeUser = (name: string, c: AccountChange) => accountsCall("PUT", userPath(name), c)
export const deleteUser = (name: string, home: boolean) => accountsCall("DELETE", userPath(name, home ? "?home=1" : ""))
export const setUserPassword = (name: string, password: string) => accountsCall("PUT", userPath(name, "/password"), { password })
export const lockUserPassword = (name: string, locked: boolean) => accountsCall("PUT", userPath(name, "/lock"), { locked })
export const setUserSSH = (name: string, access: SSHAccess) => accountsCall("PUT", userPath(name, "/ssh"), { access })
export const addUserKeys = (name: string, keys: string) => accountsCall("POST", userPath(name, "/keys"), { keys })
export const removeUserKey = (name: string, fingerprint: string) =>
  accountsCall("DELETE", userPath(name, `/keys?fingerprint=${encodeURIComponent(fingerprint)}`))
// isNew: password becomes the account's; otherwise it is the one it has.
export const addSmbUser = (name: string, password: string, isNew: boolean) => accountsCall("PUT", userPath(name, "/samba"), { password, new: isNew })
export const removeSmbUser = (name: string) => accountsCall("DELETE", userPath(name, "/samba"))
export const confirmSSH = () => accountsCall("POST", "/ssh/confirm")
export const revertSSH = () => accountsCall("POST", "/ssh/revert")
export const createGroup = (g: NewGroup) => accountsCall("POST", "/groups", g)
export const setGroupMembers = (name: string, members: string[]) => accountsCall("PUT", `/groups/${encodeURIComponent(name)}`, { members })
export const deleteGroup = (name: string) => accountsCall("DELETE", `/groups/${encodeURIComponent(name)}`)

// --- Scheduler (cron + timers) ---
export class SchedulerError extends Error {
  readonly data?: SchedulerData
  constructor(message: string, data?: SchedulerData) {
    super(message)
    this.data = data
  }
}
async function schedulerCall(method: string, path: string, body?: unknown): Promise<SchedulerData> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { scheduler?: SchedulerData; error?: string }
  if (!res.ok || !b.scheduler) throw new SchedulerError(b.error ?? `${method} ${path}: ${res.status}`, b.scheduler)
  return b.scheduler
}
export async function getScheduler(): Promise<SchedulerData> {
  return schedulerCall("GET", "/api/scheduler")
}
export async function saveCronJob(req: CronJobRequest): Promise<SchedulerData> {
  return schedulerCall("POST", "/api/scheduler/jobs", req)
}
export async function deleteCronJob(id: string, rev: string): Promise<SchedulerData> {
  return schedulerCall("DELETE", `/api/scheduler/jobs/${encodeURIComponent(id)}?rev=${encodeURIComponent(rev)}`)
}

// --- Backup and restore (throttled rsync) ---
export class BackupError extends Error {
  readonly data?: BackupData
  constructor(message: string, data?: BackupData) {
    super(message)
    this.data = data
  }
}
async function backupCall(method: string, path: string, body?: unknown): Promise<BackupData> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { backups?: BackupData; error?: string }
  if (!res.ok || !b.backups) throw new BackupError(b.error ?? `${method} ${path}: ${res.status}`, b.backups)
  return b.backups
}
export async function getBackups(): Promise<BackupData> {
  return backupCall("GET", "/api/backups")
}
export async function saveBackupJob(req: BackupJobRequest): Promise<BackupData> {
  return backupCall("POST", "/api/backups/jobs", req)
}
export async function deleteBackupRun(id: string): Promise<BackupData> {
  return backupCall("DELETE", `/api/backups/runs/${encodeURIComponent(id)}`)
}
export async function clearBackupHistory(): Promise<BackupData> {
  return backupCall("DELETE", "/api/backups/runs")
}
export async function deleteBackupJob(id: string): Promise<BackupData> {
  return backupCall("DELETE", `/api/backups/jobs/${encodeURIComponent(id)}`)
}
export async function runBackupJob(id: string): Promise<BackupData> {
  return backupCall("POST", `/api/backups/jobs/${encodeURIComponent(id)}/run`)
}
export async function cancelBackupRun(): Promise<BackupData> {
  return backupCall("POST", "/api/backups/cancel")
}
export async function pauseBackupRun(): Promise<BackupData> {
  return backupCall("POST", "/api/backups/pause")
}
export async function resumeBackupRun(): Promise<BackupData> {
  return backupCall("POST", "/api/backups/resume")
}
export interface BackupStreamHandlers {
  onRun: (run: BackupRun | null) => void
  onLines: (lines: BackupLogLine[]) => void
  onLine: (line: BackupLogLine) => void
  onDone: (run: BackupRun | null) => void
  onOpen?: () => void
  onError?: () => void
}
// openBackupStream tails the run in progress (tail -f over SSE). EventSource
// reconnects on its own; every connect starts with the run and its log tail.
export function openBackupStream(h: BackupStreamHandlers): () => void {
  const es = new EventSource(streamUrl("/api/backups/stream"))
  const on = <T,>(event: string, f: (v: T) => void) =>
    es.addEventListener(event, (e) => {
      try {
        f(JSON.parse((e as MessageEvent).data) as T)
      } catch {
        // a malformed frame is skipped
      }
    })
  on<BackupRun | null>("run", h.onRun)
  on<BackupLogLine[] | null>("lines", (l) => h.onLines(l ?? []))
  on<BackupLogLine>("line", h.onLine)
  on<BackupRun | null>("done", h.onDone)
  es.onopen = () => h.onOpen?.()
  es.onerror = () => h.onError?.()
  return () => es.close()
}
export async function restoreBackup(req: RestoreRequest): Promise<BackupData> {
  return backupCall("POST", "/api/backups/restore", req)
}
export async function browseFolder(path: string): Promise<BrowseData> {
  const res = await fetch(`/api/backups/browse?path=${encodeURIComponent(path)}`)
  if (!res.ok) throw await errorOf(res, `browse ${path}`)
  return (await res.json()) as BrowseData
}

// --- Containers ---
async function containersCall<T>(path: string, label: string): Promise<T> {
  const res = await fetch(path)
  if (!res.ok) throw await errorOf(res, label)
  return (await res.json()) as T
}
export async function getContainers(): Promise<ContainersData> {
  return containersCall("/api/containers", "containers")
}
// getContainersOf reads one machine's, whatever the selector shows.
export async function getContainersOf(node: string): Promise<ContainersData> {
  const res = await globalThis.fetch("/api/containers", { headers: { "X-Cortex-Node": node } })
  return json<ContainersData>(res, `containers of ${node}`)
}
export async function getContainer(id: string): Promise<ContainerDetail> {
  return containersCall(`/api/containers/${id}`, "container")
}
export async function getContainerSecret(id: string, name: string): Promise<ContainerSecret> {
  return containersCall(`/api/containers/${id}/env/${encodeURIComponent(name)}`, name)
}
export async function getContainerSize(id: string): Promise<ContainerSize> {
  return containersCall(`/api/containers/${id}/size`, "size")
}
const ofFile = (id: string, what: string, path: string) => `/api/containers/${id}/${what}?${new URLSearchParams({ path })}`
export async function getContainerPlaces(id: string): Promise<ContainerPlaces> {
  return containersCall(`/api/containers/${id}/places`, "folders")
}
export async function getContainerFolder(id: string, path: string): Promise<ContainerFolder> {
  return containersCall(ofFile(id, "folder", path), "folder")
}
export async function getContainerFile(id: string, path: string): Promise<ContainerText> {
  return containersCall(ofFile(id, "file", path), "file")
}
export async function getContainerFileVersions(id: string, path: string): Promise<ContainerFileVersions> {
  return containersCall(ofFile(id, "file/versions", path), "versions")
}
export async function getContainerFileVersion(id: string, path: string, version: string): Promise<ContainerText> {
  return containersCall(ofFile(id, `file/versions/${encodeURIComponent(version)}`, path), "version")
}
// FileChangedError: the file is another than the one the edit was made from.
export class FileChangedError extends Error {}
// writeContainerFile saves a file, or applies it: the container restarts
// with it, or gets the old one back.
export async function writeContainerFile(id: string, d: ContainerTextEdit, apply: boolean): Promise<ContainerFileOutcome> {
  const res = await (apply ? send("POST", `/api/containers/${id}/file/apply`, d) : send("PUT", `/api/containers/${id}/file`, d))
  if (res.status === 412) throw new FileChangedError("It was changed meanwhile")
  if (!res.ok) throw await errorOf(res, "file")
  return (await res.json()) as ContainerFileOutcome
}
export async function changeContainerFile(id: string, what: "make" | "rename" | "delete", d: ContainerFileChange): Promise<void> {
  return containersDo(what === "delete" ? "DELETE" : "POST", `/api/containers/${id}/file${what === "rename" ? "/rename" : ""}`, what, d)
}
export async function getContainerActivity(of: { name?: string; stack?: string }): Promise<ContainerActivity> {
  return containersCall(`/api/containers/activity?${new URLSearchParams(of)}`, "activity")
}
// A lifecycle verb on one container or a whole stack. confirm is the typed
// name, for what is protected.
export type ContainerVerb = "start" | "stop" | "restart" | "kill" | "remove"
async function containersDo(method: string, path: string, label: string, body: unknown): Promise<void> {
  const res = await send(method, path, body)
  if (!res.ok) throw await errorOf(res, label)
}
export async function actContainer(id: string, verb: ContainerVerb, confirm?: string): Promise<void> {
  if (verb === "remove") return containersDo("DELETE", `/api/containers/${id}`, verb, { confirm })
  return containersDo("POST", `/api/containers/${id}/${verb}`, verb, { confirm })
}
export async function actStack(name: string, verb: "start" | "stop" | "restart", confirm?: string): Promise<void> {
  return containersDo("POST", `/api/containers/stacks/${encodeURIComponent(name)}/${verb}`, verb, { confirm })
}
export async function protectContainer(id: string, on: boolean): Promise<void> {
  return containersDo("PUT", `/api/containers/${id}/protected`, "protection", { on })
}
const stackPath = (name: string) => `/api/containers/stacks/${encodeURIComponent(name)}`
async function stackPost<T>(path: string, label: string, body: unknown): Promise<T> {
  const res = await send("POST", path, body)
  if (!res.ok) throw await errorOf(res, label)
  return (await res.json()) as T
}
export async function checkStack(d: StackDraft): Promise<StackCheck> {
  return stackPost("/api/containers/stacks/check", "check", d)
}
export async function deployStack(d: StackDraft): Promise<StackJob> {
  return stackPost(`${stackPath(d.name)}/deploy`, "deploy", d)
}
// tuneStack reads the ports and limits of a Compose file, after writing
// the given ones into it.
export async function tuneStack(compose: string, services: ServiceTuning[] = []): Promise<StackTuning> {
  return stackPost("/api/containers/stacks/tune", "ports and limits", { compose, services })
}
export async function checkUpdates(): Promise<void> {
  return containersDo("POST", "/api/containers/updates", "updates", {})
}
export async function updateStack(name: string, u: StackUpdate): Promise<StackJob> {
  return stackPost(`${stackPath(name)}/update`, "update", u)
}
export async function goBackStack(name: string, confirm?: string): Promise<StackJob> {
  return stackPost(`${stackPath(name)}/back`, "back", { confirm })
}
// readPortainer reads a Portainer server's stacks. The token is sent once
// and not kept.
export async function readPortainer(l: PortainerLogin): Promise<StackProposals> {
  return stackPost("/api/containers/portainer", "stacks", l)
}
export async function proposeStack(name: string): Promise<StackProposal> {
  return containersCall(`${stackPath(name)}/proposal`, "files")
}
export async function proposeContainer(id: string): Promise<StackProposal> {
  return containersCall(`/api/containers/${id}/proposal`, "files")
}
// adoptStack keeps a stack's files in Cortex. Nothing is deployed.
export async function adoptStack(d: StackDraft): Promise<void> {
  await stackPost(`${stackPath(d.name)}/adopt`, "files", d)
}
export async function removeStack(name: string, o: StackRemoval): Promise<StackJob> {
  return stackPost(`${stackPath(name)}/remove`, "remove", o)
}
export async function getStackFiles(name: string): Promise<StackFiles> {
  return containersCall(`${stackPath(name)}/files`, "files")
}
export async function getStackHistory(name: string): Promise<StackHistory> {
  return containersCall(`${stackPath(name)}/history`, "history")
}
export async function getStackVersion(name: string, id: string): Promise<StackVersion> {
  return containersCall(`${stackPath(name)}/history/${id}`, "version")
}
export async function getImages(): Promise<ContainerImages> {
  return containersCall("/api/containers/images", "images")
}
export async function getVolumes(): Promise<ContainerVolumes> {
  return containersCall("/api/containers/volumes", "volumes")
}
export async function getVolumeSizes(): Promise<ContainerVolumeSizes> {
  return containersCall("/api/containers/volumes/sizes", "sizes")
}
export async function getNetworks(): Promise<ContainerNetworks> {
  return containersCall("/api/containers/networks", "networks")
}
// removeThing deletes an image or network by id, a volume by name; confirm
// is the word a volume asks for.
export async function removeThing(kind: "images" | "volumes" | "networks", id: string, confirm?: string): Promise<void> {
  return containersDo("DELETE", `/api/containers/${kind}/${encodeURIComponent(id)}`, "remove", { confirm })
}
export async function createVolume(name: string): Promise<void> {
  return containersDo("POST", "/api/containers/volumes", "volume", { name })
}
export async function createNetwork(d: ContainerNetworkDraft): Promise<void> {
  return containersDo("POST", "/api/containers/networks", "network", d)
}
export async function pullImage(image: string): Promise<StackJob> {
  return stackPost("/api/containers/images/pull", "pull", { image })
}
export async function getRegistries(): Promise<ContainerRegistries> {
  return containersCall("/api/containers/registries", "registries")
}
export async function addRegistry(l: RegistryLogin): Promise<void> {
  return containersDo("POST", "/api/containers/registries", "registry", l)
}
export async function removeRegistry(host: string): Promise<void> {
  return containersDo("DELETE", `/api/containers/registries/${encodeURIComponent(host)}`, "registry", {})
}
// openPullJob follows the download of an image.
export function openPullJob(image: string, h: JobHandlers): () => void {
  return openJob(`/api/containers/images/pull/stream?image=${encodeURIComponent(image)}`, h)
}
type JobHandlers = { onOpen: () => void; onFrame: (f: StackJobFrame) => void }
// openStackJob follows a stack's deploy or removal. Every (re)connection
// starts over from its first line; it closes itself when the job ends.
export function openStackJob(name: string, h: JobHandlers): () => void {
  return openJob(`${stackPath(name)}/job/stream`, h)
}
function openJob(path: string, h: JobHandlers): () => void {
  const es = new EventSource(streamUrl(path))
  es.onopen = h.onOpen
  es.addEventListener("job", (e) => {
    let f: StackJobFrame
    try {
      f = JSON.parse((e as MessageEvent).data) as StackJobFrame
    } catch {
      return // a malformed frame is skipped
    }
    h.onFrame(f)
    if (f.job.state !== "running") es.close()
  })
  return () => es.close()
}
// TerminalLink is an open terminal: what is typed, and its size.
export interface TerminalLink {
  type: (text: string) => void
  resize: (cols: number, rows: number) => void
  close: () => void
}
// openTerminal starts a shell in container id. onEnd says why it ended, once.
export function openTerminal(id: string, o: { shell: string; user: string; cols: number; rows: number }, h: { onData: (b: Uint8Array) => void; onEnd: (why: string) => void }): TerminalLink {
  const url = new URL(streamUrl(`/api/containers/${id}/terminal`), location.href)
  url.protocol = url.protocol === "https:" ? "wss:" : "ws:"
  for (const [k, v] of Object.entries(o)) if (v) url.searchParams.set(k, String(v))
  const ws = new WebSocket(url)
  ws.binaryType = "arraybuffer"
  const bytes = new TextEncoder()
  let why = "The connection was lost."
  ws.onmessage = (e: MessageEvent<string | ArrayBuffer>) => {
    if (typeof e.data !== "string") return h.onData(new Uint8Array(e.data))
    why = (JSON.parse(e.data) as TerminalMessage).end ?? why
  }
  ws.onclose = () => h.onEnd(why)
  const send = (v: string | Uint8Array<ArrayBuffer>) => ws.readyState === WebSocket.OPEN && ws.send(v)
  return {
    type: (text) => void send(bytes.encode(text)),
    resize: (cols, rows) => void send(JSON.stringify({ cols, rows } satisfies TerminalMessage)),
    close: () => {
      ws.onclose = null
      ws.close()
    },
  }
}
// openContainerLogs follows what containers write: the last tail lines of
// each, then what comes. onOpen runs at each (re)connection, which starts
// over from those last lines.
export function openContainerLogs(ids: string[], tail: number, h: { onOpen: () => void; onLogs: (l: ContainerLogs) => void; onError: (refused: boolean) => void }): () => void {
  const url = streamUrl("/api/containers/logs/stream")
  const es = new EventSource(`${url}${url.includes("?") ? "&" : "?"}ids=${ids.join(",")}&tail=${tail}`)
  es.onopen = h.onOpen
  es.addEventListener("logs", (e) => {
    try {
      h.onLogs(JSON.parse((e as MessageEvent).data) as ContainerLogs)
    } catch {
      // a malformed frame is skipped
    }
  })
  es.onerror = () => h.onError(es.readyState === EventSource.CLOSED)
  return () => es.close()
}
// openContainersStream follows the Containers page: the whole page at once,
// then again on every change, and what runs uses every two seconds. refused: the server answered with an error, so
// EventSource gave up; otherwise it reconnects on its own.
export function openContainersStream(h: { onData: (d: ContainersData) => void; onUsage: (u: ContainerUsage) => void; onError: (refused: boolean) => void }): () => void {
  const es = new EventSource(streamUrl("/api/containers/stream"))
  es.addEventListener("containers", (e) => {
    try {
      h.onData(JSON.parse((e as MessageEvent).data) as ContainersData)
    } catch {
      // a malformed frame is skipped; the next one replaces it
    }
  })
  es.addEventListener("usage", (e) => {
    try {
      h.onUsage(JSON.parse((e as MessageEvent).data) as ContainerUsage)
    } catch {
      // as above
    }
  })
  es.onerror = () => h.onError(es.readyState === EventSource.CLOSED)
  return () => es.close()
}

// --- Network gateway (LAN, NAT, VPN policy routing) ---
export class GatewayError extends Error {
  readonly data?: GatewayData
  constructor(message: string, data?: GatewayData) {
    super(message)
    this.data = data
  }
}
async function gatewayCall(method: string, path: string, body?: unknown): Promise<GatewayData> {
  const node = targetNode ?? ""
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { gateway?: GatewayData; error?: string }
  if (!res.ok || !b.gateway) throw new GatewayError(b.error ?? `${method} ${path}: ${res.status}`, b.gateway)
  void keepNetwork(node, b.gateway.pending)
  return b.gateway
}
export async function getGateway(): Promise<GatewayData> {
  return gatewayCall("GET", "/api/gateway")
}
// getDnsServers lists what answers DNS on the router's machine.
export async function getDnsServers(): Promise<DnsServer[]> {
  const res = await send("GET", "/api/gateway/dns")
  const b = (await res.json().catch(() => ({}))) as Partial<DnsServers> & { error?: string }
  if (!res.ok || !b.servers) throw new Error(b.error ?? `DNS servers: ${res.status}`)
  return b.servers
}
export async function setLan(lan: LanConfig | null): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/lan", { lan })
}
export async function setVpn(r: VpnRequest): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/vpn", r)
}
export async function setVpnPolicies(r: PoliciesRequest): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/policies", r)
}
// LAN devices: fixed addresses (the whole list), forgetting one device, and
// removing duplicates (one entry per MAC, the fixed address first).
export async function setReservations(reservations: DhcpReservation[]): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/reservations", { reservations })
}
// renameClient sets the name a device is listed under; "" is its own again.
export async function renameClient(mac: string, name: string): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/clients/name", { mac, name })
}
export async function forgetClient(ip: string): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/clients/forget", { ip })
}
export async function cleanClients(): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/clients/clean")
}
// --- Firewall (aliases, rules, static routes; the router's) ---
export class FirewallError extends Error {
  readonly firewall?: FirewallData
  constructor(message: string, firewall?: FirewallData) {
    super(message)
    this.firewall = firewall
  }
}
// withLists turns a list a (possibly older) daemon sent as null into [].
function withLists(f: FirewallData): FirewallData {
  return { ...f, aliases: f.aliases ?? [], rules: f.rules ?? [], routes: f.routes ?? [], builtins: f.builtins ?? [] }
}

async function firewallCall(method: string, body?: unknown): Promise<FirewallData> {
  const node = targetNode ?? ""
  const res = await send(method, "/api/gateway/firewall", body)
  const b = (await res.json().catch(() => ({}))) as { firewall?: FirewallData; error?: string }
  if (!res.ok || !b.firewall) throw new FirewallError(b.error ?? `firewall: ${res.status}`, b.firewall && withLists(b.firewall))
  void keepNetwork(node, b.firewall.pending)
  return withLists(b.firewall)
}
export const getFirewall = () => firewallCall("GET")
// setFirewall replaces the aliases, rules and routes; like every gateway
// change it is undone when the server gets out of reach (keepNetwork).
export const setFirewall = (f: FirewallConfig) => firewallCall("PUT", f)

export async function switchUsbNic(device: string): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/usb-switch", { device })
}
// setIface stores a port's own setting; null hands it back to the system.
export async function setIface(iface: string, config: IfaceConfig | null): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/iface", { iface, config })
}
export async function dhcpAction(iface: string, action: "renew" | "release"): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/dhcp", { iface, action })
}
export async function setMdns(r: MdnsRequest): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/mdns", r)
}
// dnsmasqAction restarts Cortex's DHCP server, or takes port 53 back from the
// dnsmasq package's own service first.
export async function dnsmasqAction(action: "restart" | "take-over"): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/dnsmasq", { action })
}
export async function setAutoHeal(enabled: boolean): Promise<GatewayData> {
  return gatewayCall("PUT", "/api/gateway/autoheal", { enabled })
}
export async function repairRouting(): Promise<GatewayData> {
  return gatewayCall("POST", "/api/gateway/routing/repair")
}

// --- System dependencies (dpkg state, apt installs) ---
export class DepsError extends Error {
  readonly data?: DepsData
  constructor(message: string, data?: DepsData) {
    super(message)
    this.data = data
  }
}
async function depsCall(method: string, path: string, body?: unknown): Promise<DepsData> {
  const res = await send(method, path, body)
  const b = (await res.json().catch(() => ({}))) as { deps?: DepsData; error?: string }
  if (!res.ok || !b.deps) throw new DepsError(b.error ?? `${method} ${path}: ${res.status}`, b.deps)
  return b.deps
}
export async function getDeps(): Promise<DepsData> {
  return depsCall("GET", "/api/deps")
}
export async function dismissDepsJob(id: number): Promise<DepsData> {
  return depsCall("POST", "/api/deps/dismiss", { id } satisfies DepsDismissRequest)
}
export async function installDeps(ids: string[], reinstall: boolean): Promise<DepsData> {
  return depsCall("POST", "/api/deps/install", { ids, reinstall } satisfies DepsInstallRequest)
}
// uninstallDeps purges catalog ids, their config files and what apt pulled
// in only for them.
export async function uninstallDeps(ids: string[]): Promise<DepsData> {
  return depsCall("POST", "/api/deps/uninstall", { ids } satisfies DepsUninstallRequest)
}

// --- Updates (the machine's packages, its services and automatic updates) ---
// UpdatesError carries the page's fresh state when the server sent it along.
export class UpdatesError extends Error {
  data?: UpdatesData
  constructor(message: string, data?: UpdatesData) {
    super(message)
    this.data = data
  }
}
async function updatesCall(method: string, path: string, body?: unknown): Promise<UpdatesData> {
  const res = await send(method, `/api/updates${path}`, body)
  const b = (await res.json().catch(() => ({}))) as { updates?: UpdatesData; error?: string }
  if (!res.ok || !b.updates) throw new UpdatesError(b.error ?? `${method} /api/updates${path}: ${res.status}`, b.updates)
  return b.updates
}
export const getUpdates = () => updatesCall("GET", "")
export const checkPackages = () => updatesCall("POST", "/check")
export const runUpdates = (names: string[], remove: string[]) => updatesCall("POST", "/run", { names, remove } satisfies UpdatesRequest)
export const restartStale = (names: string[]) => updatesCall("POST", "/services", { names, remove: [] } satisfies UpdatesRequest)
export const holdPackage = (name: string, held: boolean) => updatesCall("PUT", "/hold", { name, held } satisfies UpdatesHold)
export const setAutoUpdates = (a: AutoSettings) => updatesCall("PUT", "/auto", a)
export const dismissUpdatesJob = (id: string) => updatesCall("DELETE", `/job/${encodeURIComponent(id)}`)
export async function previewUpdates(names: string[]): Promise<UpdatesPreview> {
  const res = await send("POST", "/api/updates/preview", { names, remove: [] } satisfies UpdatesRequest)
  const b = (await res.json().catch(() => ({}))) as { preview?: UpdatesPreview; error?: string }
  if (!res.ok || !b.preview) throw new Error(b.error ?? `POST /api/updates/preview: ${res.status}`)
  return b.preview
}

// --- Kernel (driver options and boot flags of one machine) ---
// KernelError carries the page's fresh state when the server sent it along.
export class KernelError extends Error {
  data?: KernelData
  constructor(message: string, data?: KernelData) {
    super(message)
    this.data = data
  }
}
async function kernelCall(method: string, path: string, body?: unknown): Promise<KernelData> {
  const res = await send(method, `/api/kernel${path}`, body)
  const b = (await res.json().catch(() => ({}))) as { kernel?: KernelData; error?: string }
  if (!res.ok || !b.kernel) throw new KernelError(b.error ?? `${method} /api/kernel${path}: ${res.status}`, b.kernel)
  return b.kernel
}
export const getKernel = () => kernelCall("GET", "")
export const setKernelOption = (r: KernelOptionRequest) => kernelCall("PUT", "/option", r)
export const setKernelFlag = (flag: string, remove: boolean) => kernelCall("PUT", "/flag", { flag, remove } satisfies KernelFlagRequest)
export const endKernelTrial = (keep: boolean) => kernelCall("POST", "/trial", { keep } satisfies KernelTrialRequest)
export async function getKernelCatalog(): Promise<KernelCatalog> {
  const res = await send("GET", "/api/kernel/catalog")
  const b = (await res.json().catch(() => ({}))) as { catalog?: KernelCatalog; error?: string }
  if (!res.ok || !b.catalog) throw new Error(b.error ?? `GET /api/kernel/catalog: ${res.status}`)
  return b.catalog
}
export async function getKernelDriver(name: string): Promise<KernelDriver> {
  const res = await send("GET", `/api/kernel/drivers/${encodeURIComponent(name)}`)
  const b = (await res.json().catch(() => ({}))) as { driver?: KernelDriver; error?: string }
  if (!res.ok || !b.driver) throw new Error(b.error ?? `GET /api/kernel/drivers/${name}: ${res.status}`)
  return b.driver
}

// --- Security (this instance's web server and sessions) ---
// Served by the core the browser talks to, never forwarded to another node.
export type SecurityMode = "auto" | "custom" | "proxy"
export type SecuritySettings = { mode: SecurityMode; trustedProxies: string[] }
export type SecurityCert = {
  subject: string
  dnsNames: string[]
  ips: string[]
  notAfter: string
  sha256: string
  selfMade: boolean
}
export type SecuritySession = {
  id: string
  user: string
  created: string
  lastSeen: string
  expires: string
  remember: boolean
  ua: string
  current: boolean
}
export type SecurityData = {
  settings: SecuritySettings
  cert: SecurityCert | null
  sessions: SecuritySession[]
  notice?: string
}
async function securityCall(method: string, path: string, body?: unknown): Promise<SecurityData> {
  const res = await send(method, path, body)
  if (!res.ok) throw await errorOf(res, `${method} ${path}`)
  return (await res.json()) as SecurityData
}
export async function getSecurity(): Promise<SecurityData> {
  return securityCall("GET", "/api/security")
}
export async function saveSecurity(settings: SecuritySettings): Promise<SecurityData> {
  return securityCall("PUT", "/api/security", settings)
}
export async function uploadCertificate(certPem: string, keyPem: string): Promise<SecurityData> {
  return securityCall("PUT", "/api/security/certificate", { certPem, keyPem })
}
export async function removeCertificate(): Promise<SecurityData> {
  return securityCall("DELETE", "/api/security/certificate")
}
export async function revokeSession(id: string): Promise<void> {
  const res = await send("DELETE", `/api/security/sessions/${encodeURIComponent(id)}`)
  if (!res.ok) throw await errorOf(res, "revoke session")
}

// --- Moving a stack to another machine (the master's own routes) ---
// getMoves is null where nothing can move: a node's own page.
export async function getMoves(): Promise<Moves | null> {
  const res = await fetch("/api/moves")
  if (res.status === 404 || res.status === 501) return null
  if (!res.ok) throw await errorOf(res, "moves")
  return (await res.json()) as Moves
}
export async function lookMove(p: MovePlan): Promise<MoveSource> {
  return stackPost("/api/moves/look", "look", p)
}
export async function sizeMove(from: string, paths: string[]): Promise<MoveSizes> {
  return stackPost(`/api/moves/sizes?${new URLSearchParams({ from })}`, "sizes", { paths })
}
export async function checkMove(p: MovePlan): Promise<MoveCheck> {
  return stackPost("/api/moves/check", "check", p)
}
export async function findPointers(p: MovePlan): Promise<MovePointers> {
  return stackPost("/api/moves/pointers", "settings", p)
}
export async function startMove(p: MovePlan): Promise<Move> {
  return stackPost("/api/moves", "move", p)
}
export type MoveVerb = "switch" | "cancel" | "retry"
export async function actMove(id: string, verb: MoveVerb): Promise<Move> {
  return stackPost(`/api/moves/${id}/${verb}`, verb, {})
}
export async function forgetMove(id: string): Promise<void> {
  return containersDo("DELETE", `/api/moves/${id}`, "dismiss", {})
}
// getFoldersOf lists folders of one machine, whatever the selector shows.
export async function getFoldersOf(node: string, path: string): Promise<ContainerFolders> {
  const res = await globalThis.fetch(`/api/containers/move/folders?${new URLSearchParams({ path })}`, { headers: { "X-Cortex-Node": node } })
  if (!res.ok) throw await errorOf(res, "folders")
  return (await res.json()) as ContainerFolders
}
