import { useCallback, useEffect, useState, type ChangeEvent } from "react"

import { ActionsMenu } from "@/components/molecules/actions-menu"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Panel } from "@/components/atoms/panel"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import {
  getSecurity,
  removeCertificate,
  revokeSession,
  saveSecurity,
  uploadCertificate,
  type SecurityData,
  type SecurityMode,
} from "@/lib/api"
import { Icon, DeleteIcon, LoadingIcon, LockIcon, LogoutIcon, RefreshIcon, ShieldIcon } from "@/lib/icons"
import { toast } from "@/lib/toast"

const MODES: { mode: SecurityMode; label: string; hint: string }[] = [
  { mode: "auto", label: "Automatic certificate", hint: "https with a certificate Cortex makes and renews itself." },
  { mode: "custom", label: "Custom certificate", hint: "https with a certificate and key you upload." },
  { mode: "proxy", label: "Behind a reverse proxy", hint: "Plain HTTP; a trusted proxy terminates TLS." },
]

const MODE_LABEL: Record<SecurityMode, string> = { auto: "Automatic certificate", custom: "Custom certificate", proxy: "Behind a reverse proxy" }

type Confirm = { title: string; body: string; action: string; run: () => Promise<void> }

const proxyList = (text: string) => text.split(/[\s,]+/).map((p) => p.trim()).filter(Boolean)

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : "-")

const textarea =
  "w-full rounded-lg border border-line bg-background px-2.5 py-2 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"

// SecurityPage manages this instance's web server and sign-ins: the HTTPS
// mode (self-made certificate, an uploaded one, or plain HTTP behind trusted
// proxies) and the active sessions. Every core manages its own; the API never
// forwards these calls to another node.
export function SecurityPage({ user, onLogoutAll }: { user?: string | null; onLogoutAll?: () => Promise<void> }) {
  const [data, setData] = useState<SecurityData | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(false)
  const [choice, setChoice] = useState<SecurityMode>("auto")
  const [proxies, setProxies] = useState("")
  const [certPem, setCertPem] = useState("")
  const [keyPem, setKeyPem] = useState("")
  const [confirm, setConfirm] = useState<Confirm | null>(null)
  const [busy, setBusy] = useState(false)

  const show = useCallback((d: SecurityData) => {
    setData(d)
    setChoice(d.settings.mode)
    setProxies(d.settings.trustedProxies.join("\n"))
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      show(await getSecurity())
      setError("")
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }, [show])
  useEffect(() => {
    void load()
  }, [load])

  async function run(label: string, f: () => Promise<void>) {
    setBusy(true)
    try {
      await f()
      setConfirm(null)
    } catch (e) {
      toast.error(label, e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  const current = data?.settings
  const changed =
    !!current &&
    (choice !== current.mode || (choice === "proxy" && proxyList(proxies).join(",") !== current.trustedProxies.join(",")))
  // Custom mode starts from an upload; the Apply button switches to the others.
  const canApply = changed && choice !== "custom" && (choice !== "proxy" || proxyList(proxies).length > 0)

  function askApply() {
    const settings = { mode: choice, trustedProxies: choice === "proxy" ? proxyList(proxies) : current?.trustedProxies ?? [] }
    setConfirm({
      title: `Switch to ${MODE_LABEL[choice]}?`,
      body:
        choice === "proxy"
          ? "This port stops serving https itself and trusts the listed proxies for the client address. Reach Cortex through your proxy afterwards."
          : "New connections get the self-made certificate. Browsers may ask you to trust it again.",
      action: "Switch mode",
      run: async () => {
        const d = await saveSecurity(settings)
        show(d)
        toast.success("HTTPS mode changed", d.notice)
      },
    })
  }

  function askUpload() {
    setConfirm({
      title: "Use this certificate?",
      body: "The port switches to the uploaded certificate for every new connection.",
      action: "Upload certificate",
      run: async () => {
        show(await uploadCertificate(certPem, keyPem))
        setCertPem("")
        setKeyPem("")
        toast.success("Certificate installed")
      },
    })
  }

  function askRemove() {
    setConfirm({
      title: "Remove the custom certificate?",
      body: "The port goes back to the self-made certificate.",
      action: "Remove certificate",
      run: async () => {
        show(await removeCertificate())
        toast.success("Automatic certificate in use")
      },
    })
  }

  function askSignOutAll() {
    setConfirm({
      title: "Sign out everywhere?",
      body: "Every session on every device ends, this one included.",
      action: "Sign out everywhere",
      run: async () => {
        await onLogoutAll?.()
      },
    })
  }

  async function revoke(id: string, own: boolean) {
    await run("Could not revoke the session", async () => {
      await revokeSession(id)
      toast.success(own ? "This session ended" : "Session revoked")
      if (!own) await load()
    })
  }

  const readFile = (set: (v: string) => void) => (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    if (f) void f.text().then(set)
  }

  return (
    <div className="flex flex-col gap-4">
      <HeaderActions>
        <Button variant="ghost" className="rounded-lg" onClick={load} disabled={loading} aria-label="Refresh security">
          <Icon icon={RefreshIcon} size={15} className={loading ? "animate-spin" : undefined} />
          <span className="hidden sm:inline">Refresh</span>
        </Button>
        {onLogoutAll && (
          <Button variant="ghost" className="rounded-lg" onClick={askSignOutAll} aria-label="Sign out everywhere">
            <Icon icon={LogoutIcon} size={15} />
            <span className="hidden sm:inline">Sign out everywhere</span>
          </Button>
        )}
      </HeaderActions>

      {error && !data ? (
        <Panel className="text-sm text-danger">Could not load security settings: {error}</Panel>
      ) : data === null ? (
        <Panel className="flex items-center justify-center text-muted-foreground">
          <Icon icon={LoadingIcon} size={22} className="animate-spin" />
        </Panel>
      ) : (
        <>
          <Panel className="flex flex-col gap-4" data-testid="https-card">
            <h2 className="flex items-center gap-2 text-sm font-medium text-foreground">
              <Icon icon={ShieldIcon} size={18} className="text-brand" />
              HTTPS
            </h2>
            <fieldset className="flex flex-col gap-2">
              <legend className="sr-only">HTTPS mode</legend>
              {MODES.map((m) => (
                <label key={m.mode} className="flex items-start gap-2 text-sm">
                  <input type="radio" name="https-mode" className="mt-1" value={m.mode} checked={choice === m.mode}
                    onChange={() => setChoice(m.mode)} aria-label={m.label} />
                  <span>
                    <span className="text-foreground">{m.label}</span>
                    {current?.mode === m.mode && <span className="ml-2 rounded-md bg-muted px-1.5 py-0.5 text-2xs text-muted-foreground">In use</span>}
                    <span className="block text-xs text-muted-foreground">{m.hint}</span>
                  </span>
                </label>
              ))}
            </fieldset>

            {choice === "proxy" && (
              <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                Trusted proxies (one IP or CIDR per line)
                <textarea className={textarea} rows={3} value={proxies} onChange={(e) => setProxies(e.target.value)}
                  aria-label="Trusted proxies" placeholder="192.168.1.10" />
              </label>
            )}

            {choice === "custom" && (
              <div className="flex flex-col gap-2" data-testid="cert-upload">
                <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                  Certificate (PEM, chain included)
                  <textarea className={textarea} rows={4} value={certPem} onChange={(e) => setCertPem(e.target.value)}
                    aria-label="Certificate PEM" placeholder="-----BEGIN CERTIFICATE-----" />
                  <input type="file" accept=".pem,.crt,.cer" className="text-xs" aria-label="Certificate file"
                    onChange={readFile(setCertPem)} />
                </label>
                <label className="flex flex-col gap-1 text-xs text-muted-foreground">
                  Private key (PEM)
                  <textarea className={textarea} rows={4} value={keyPem} onChange={(e) => setKeyPem(e.target.value)}
                    aria-label="Private key PEM" placeholder="-----BEGIN PRIVATE KEY-----" />
                  <input type="file" accept=".pem,.key" className="text-xs" aria-label="Private key file"
                    onChange={readFile(setKeyPem)} />
                </label>
                <div className="flex gap-2">
                  <Button className="rounded-lg" disabled={!certPem.trim() || !keyPem.trim() || busy} onClick={askUpload}>
                    Upload certificate
                  </Button>
                  {current?.mode === "custom" && (
                    <Button variant="ghost" className="rounded-lg" disabled={busy} onClick={askRemove}>
                      Use automatic certificate
                    </Button>
                  )}
                </div>
              </div>
            )}

            {choice !== "custom" && (
              <div>
                <Button className="rounded-lg" disabled={!canApply || busy} onClick={askApply}>Apply</Button>
              </div>
            )}

            {data.cert ? (
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs" data-testid="cert-info">
                <dt className="text-muted-foreground">Certificate</dt>
                <dd className="text-foreground">{data.cert.selfMade ? "Self-made" : "Uploaded"}</dd>
                <dt className="text-muted-foreground">Subject</dt>
                <dd className="font-mono break-all">{data.cert.subject}</dd>
                <dt className="text-muted-foreground">Names</dt>
                <dd className="font-mono break-all">{[...data.cert.dnsNames, ...data.cert.ips].join(", ") || "-"}</dd>
                <dt className="text-muted-foreground">Expires</dt>
                <dd className="num">{when(data.cert.notAfter)}</dd>
                <dt className="text-muted-foreground">SHA-256</dt>
                <dd className="font-mono break-all">{data.cert.sha256}</dd>
              </dl>
            ) : (
              <p className="text-xs text-muted-foreground">No certificate is served (plain HTTP).</p>
            )}
          </Panel>

          <Panel className="flex flex-col gap-2 p-2" data-testid="sessions-card">
            <h2 className="flex items-center gap-2 px-2 pt-2 text-sm font-medium text-foreground">
              <Icon icon={LockIcon} size={18} className="text-brand" />
              Sessions
            </h2>
            {user && <p className="px-2 text-xs text-muted-foreground">Signed in as <span className="text-foreground">{user}</span></p>}
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>User</TableHead>
                  <TableHead className="hidden sm:table-cell">Created</TableHead>
                  <TableHead>Last seen</TableHead>
                  <TableHead className="hidden md:table-cell">Device</TableHead>
                  <TableHead className="w-12" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.sessions.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={5} className="py-6 text-center text-sm text-muted-foreground">No sessions.</TableCell>
                  </TableRow>
                )}
                {data.sessions.map((s) => (
                  <TableRow key={s.id} data-testid="session-row">
                    <TableCell className="text-sm">
                      {s.user}
                      {s.current && <span className="ml-2 rounded-md bg-muted px-1.5 py-0.5 text-2xs text-muted-foreground">This browser</span>}
                    </TableCell>
                    <TableCell className="hidden num text-xs text-muted-foreground sm:table-cell">{when(s.created)}</TableCell>
                    <TableCell className="num text-xs text-muted-foreground">{when(s.lastSeen)}</TableCell>
                    <TableCell className="hidden max-w-0 truncate text-xs text-muted-foreground md:table-cell" title={s.ua}>{s.ua || "-"}</TableCell>
                    <TableCell>
                      <div className="flex justify-end">
                        <ActionsMenu name={`session ${s.id}`} actions={[
                          { label: "Revoke", aria: `Revoke session ${s.id}`, icon: DeleteIcon, tone: "danger", disabled: busy,
                            run: () => void revoke(s.id, s.current) },
                        ]} />
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </Panel>
        </>
      )}

      {confirm && (
        <Dialog open onOpenChange={(v) => !v && setConfirm(null)}>
          <DialogContent className="surface rounded-xl sm:max-w-md" data-testid="security-confirm">
            <DialogHeader>
              <DialogTitle>{confirm.title}</DialogTitle>
              <DialogDescription>{confirm.body}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" className="rounded-lg" onClick={() => setConfirm(null)}>Cancel</Button>
              <Button variant="destructive" className="rounded-lg" disabled={busy}
                onClick={() => void run(`Could not ${confirm.action.toLowerCase()}`, confirm.run)}>
                {confirm.action}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </div>
  )
}
