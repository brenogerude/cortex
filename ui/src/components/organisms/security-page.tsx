import { useCallback, useEffect, useState, type ChangeEvent } from "react"

import { Chip } from "@/components/atoms/chip"
import { Figure, FigureStrip } from "@/components/atoms/figure"
import { Panel } from "@/components/atoms/panel"
import { HeaderActions } from "@/components/molecules/header-actions"
import { Pager } from "@/components/molecules/pager"
import { SectionHead } from "@/components/molecules/section-head"
import { CertItem, certLook, SessionRow } from "@/components/molecules/security-items"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  getSecurity,
  removeCertificate,
  revokeSession,
  saveSecurity,
  uploadCertificate,
  type SecurityData,
  type SecurityMode,
} from "@/lib/api"
import { paginate } from "@/lib/health"
import { Icon, LoadingIcon, LockIcon, LogoutIcon, RefreshIcon, ShieldIcon } from "@/lib/icons"
import { cn } from "@/lib/utils"
import { toast } from "@/lib/toast"

const MODES: { mode: SecurityMode; label: string; hint: string }[] = [
  { mode: "auto", label: "Automatic certificate", hint: "https with a certificate Cortex makes and renews itself." },
  { mode: "custom", label: "Custom certificate", hint: "https with a certificate and key you upload." },
  { mode: "proxy", label: "Behind a reverse proxy", hint: "Plain HTTP; a trusted proxy terminates TLS." },
]

const MODE_LABEL: Record<SecurityMode, string> = { auto: "Automatic certificate", custom: "Custom certificate", proxy: "Behind a reverse proxy" }

// MODE_SHORT is a mode as the summary names it.
const MODE_SHORT: Record<SecurityMode, string> = { auto: "Automatic", custom: "Custom", proxy: "Proxy" }

type Confirm = { title: string; body: string; action: string; run: () => Promise<void> }

const proxyList = (text: string) => text.split(/[\s,]+/).map((p) => p.trim()).filter(Boolean)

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
  const [page, setPage] = useState(0)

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

  function askRevoke(id: string, own: boolean) {
    setConfirm({
      title: own ? "Sign out this browser?" : "Revoke this session?",
      body: own ? "This browser is signed out at once." : "That device is signed out at its next request and has to sign in again.",
      action: own ? "Sign out" : "Revoke session",
      run: async () => {
        await revokeSession(id)
        toast.success(own ? "This session ended" : "Session revoked")
        if (!own) await load()
      },
    })
  }

  const readFile = (set: (v: string) => void) => (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    if (f) void f.text().then(set)
  }

  const view = paginate(data?.sessions ?? [], page)
  const cert = data?.cert ? certLook(data.cert) : null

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
          <div className="rounded-lg bg-card px-4 py-3 ring-1 ring-line" data-testid="security-summary">
            <FigureStrip>
              <Figure label="HTTPS" value={MODE_SHORT[data.settings.mode]}
                sub={data.settings.mode === "proxy" ? `${data.settings.trustedProxies.length} trusted prox${data.settings.trustedProxies.length === 1 ? "y" : "ies"}` : data.cert?.selfMade ? "self-made certificate" : "uploaded certificate"} />
              <Figure label="Certificate" testId="security-cert"
                value={cert ? (cert.days < 0 ? "Expired" : `${cert.days} d`) : "None"}
                sub={cert ? (cert.days < 0 ? "renew or upload one" : "until it expires") : "plain HTTP"}
                tone={cert ? (cert.tone === "ok" ? "ok" : cert.tone === "warn" ? "warn" : "bad") : "ok"} />
              <Figure label="Sessions" value={data.sessions.length} testId="security-sessions"
                sub={`${data.sessions.filter((x) => x.remember).length} remembered`} />
              <Figure label="Signed in as" value={user || "-"} sub="this browser" />
            </FigureStrip>
          </div>

          <Panel className="flex flex-col gap-4" data-testid="https-card">
            <SectionHead icon={ShieldIcon} hue="green" title="HTTPS" sub="How this port serves the web UI and the API" />
            <fieldset className="grid gap-2 sm:grid-cols-3">
              <legend className="sr-only">HTTPS mode</legend>
              {MODES.map((m) => (
                <label key={m.mode} className={cn("flex cursor-pointer flex-col gap-1 rounded-lg p-3 text-sm ring-1 transition-colors",
                  choice === m.mode ? "bg-brand/5 ring-brand/50" : "bg-card ring-line hover:bg-muted/40")}>
                  <span className="flex items-center gap-2">
                    <input type="radio" name="https-mode" className="accent-brand" value={m.mode} checked={choice === m.mode}
                      onChange={() => setChoice(m.mode)} aria-label={m.label} />
                    <span className="font-medium text-foreground">{m.label}</span>
                    {current?.mode === m.mode && <Chip tone="ok" className="ml-auto">In use</Chip>}
                  </span>
                  <span className="text-xs text-muted-foreground">{m.hint}</span>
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
              <div className="grid gap-3 well p-3 sm:grid-cols-2" data-testid="cert-upload">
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
                <div className="sm:col-span-2">
                  <Button className="rounded-lg" disabled={!certPem.trim() || !keyPem.trim() || busy} onClick={askUpload}>
                    Upload certificate
                  </Button>
                </div>
              </div>
            )}

            {choice !== "custom" && (
              <div>
                <Button className="rounded-lg" disabled={!canApply || busy} onClick={askApply}>Apply</Button>
              </div>
            )}

            {data.cert ? (
              <CertItem cert={data.cert} busy={busy} onRemove={current?.mode === "custom" && !data.cert.selfMade ? askRemove : undefined} />
            ) : (
              <p className="well p-3 text-xs text-muted-foreground">No certificate is served (plain HTTP).</p>
            )}
          </Panel>

          <Panel className="flex flex-col gap-3" data-testid="sessions-card">
            <SectionHead icon={LockIcon} hue="blue" title="Sessions" sub={user ? `Signed in as ${user}` : "Who is signed in, and from where"} />
            {data.sessions.length === 0 ? (
              <p className="well p-3 text-center text-sm text-muted-foreground">No sessions.</p>
            ) : (
              <ul className="divide-y divide-line well p-0">
                {view.rows.map((x) => (
                  <SessionRow key={x.id} s={x} busy={busy} onRevoke={() => askRevoke(x.id, x.current)} />
                ))}
              </ul>
            )}
            <Pager view={view} total={data.sessions.length} onPage={setPage} testId="sessions-pager" />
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
