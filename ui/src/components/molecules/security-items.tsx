import { useState } from "react"

import { Chip, type ChipTone } from "@/components/atoms/chip"
import { GlyphTile } from "@/components/atoms/glyph-tile"
import { StatusBadge } from "@/components/atoms/status-badge"
import type { Tone } from "@/components/atoms/status-dot"
import { DangerZone, DetailList, DetailRow, DetailSection, DetailSheet } from "@/components/molecules/detail-sheet"
import { Button } from "@/components/ui/button"
import type { SecurityCert, SecuritySession } from "@/lib/api"
import { CertificateIcon, ChevronRightIcon, ClockIcon, Icon, LogoutIcon, MonitorIcon, PhoneIcon } from "@/lib/icons"

const DAY = 24 * 3600 * 1000

export function when(iso: string): string {
  return iso ? new Date(iso).toLocaleString() : ""
}

// certLook is how a certificate's remaining life reads: plain while it has
// more than a month, a warning in its last month, bad in its last week or
// once it expired.
export function certLook(cert: SecurityCert, now = Date.now()): { days: number; tone: Tone; chip: ChipTone; label: string } {
  const days = Math.floor((new Date(cert.notAfter).getTime() - now) / DAY)
  if (days < 0) return { days, tone: "bad", chip: "bad", label: "Expired" }
  if (days < 7) return { days, tone: "bad", chip: "bad", label: `Expires in ${days} day${days === 1 ? "" : "s"}` }
  if (days < 30) return { days, tone: "warn", chip: "warn", label: `Expires in ${days} days` }
  return { days, tone: "ok", chip: "neutral", label: `Valid ${days} days` }
}

// CertItem is the certificate the port serves: who it names, where it came
// from and how long it lasts. Its full record opens in the side sheet, with
// going back to the self-made one when an uploaded one is in use.
export function CertItem({ cert, onRemove, busy }: { cert: SecurityCert; onRemove?: () => void; busy: boolean }) {
  const [open, setOpen] = useState(false)
  const look = certLook(cert)
  const names = [...cert.dnsNames, ...cert.ips]
  const mark = <GlyphTile icon={CertificateIcon} hue={look.tone === "ok" ? "green" : "orange"} size="lg" />
  const badge = <StatusBadge tone={look.tone}>{look.tone === "ok" ? "Valid" : look.label}</StatusBadge>
  return (
    <article className="flex flex-col gap-3 well p-4" data-testid="cert-info">
      <header className="flex items-start gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <p className="truncate text-[15px] leading-5 font-semibold text-foreground">{cert.subject}</p>
          <p className="mt-0.5 truncate font-mono text-xs text-muted-foreground" title={names.join(", ")}>{names.join(", ") || "no names"}</p>
        </div>
        <div className="flex shrink-0 items-center gap-0.5">
          <span className="mr-1"><StatusBadge tone={look.tone} compact>{look.tone === "ok" ? "Valid" : look.label}</StatusBadge></span>
          <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label="Show details of the certificate" title="Names, validity, fingerprint">
            <Icon icon={ChevronRightIcon} size={14} />
          </Button>
        </div>
      </header>
      <div className="flex flex-wrap gap-1.5">
        <Chip tone={cert.selfMade ? "neutral" : "brand"}>{cert.selfMade ? "Self-made" : "Uploaded"}</Chip>
        <Chip icon={ClockIcon} tone={look.chip} testId="cert-expiry">{look.label}</Chip>
        <Chip mono title={cert.sha256}>SHA-256 {cert.sha256.slice(0, 8)}</Chip>
      </div>
      {open && (
        <DetailSheet title="Certificate" subtitle={cert.subject} mark={mark} badge={badge} onClose={() => setOpen(false)} testId="cert-details">
          <DetailSection title="Identity">
            <DetailList>
              <DetailRow k="Subject" v={cert.subject} />
              {names.map((n, i) => <DetailRow key={n} k={i === 0 ? "Names" : ""} v={n} />)}
              <DetailRow k="Source" v={cert.selfMade ? "Self-made by Cortex, renewed by it" : "Uploaded"} kind="text" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Validity">
            <DetailList>
              <DetailRow k="Expires" v={when(cert.notAfter)} kind="text" />
              <DetailRow k="Left" v={look.days >= 0 ? `${look.days} days` : "expired"} kind="num" />
            </DetailList>
          </DetailSection>
          <DetailSection title="Fingerprint">
            <p className="well break-all px-3.5 py-3 font-mono text-xs text-foreground">{cert.sha256}</p>
          </DetailSection>
          {onRemove && (
            <DangerZone testId="cert-danger" actions={[{ label: "Remove certificate", aria: "Remove the uploaded certificate", disabled: busy,
              onClick: () => { setOpen(false); onRemove() } }]}>
              The port goes back to the self-made certificate; browsers may ask you to trust it again.
            </DangerZone>
          )}
        </DetailSheet>
      )}
    </article>
  )
}

// deviceOf names the browser and system a session signed in from, read from
// its user agent ("" when it says nothing known).
export function deviceOf(ua: string): { label: string; phone: boolean } {
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : ""
  const os = /iPhone|iPad/.test(ua) ? "iOS" : /Android/.test(ua) ? "Android" : /Mac OS X|Macintosh/.test(ua) ? "macOS"
    : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : ""
  const label = [browser, os].filter(Boolean).join(" on ") || ua
  return { label, phone: /iPhone|Android|Mobile/.test(ua) }
}

// SessionRow is one sign-in: who, from what, and when it was last used. Its
// record and Revoke open in the side sheet.
export function SessionRow({ s, busy, onRevoke }: { s: SecuritySession; busy: boolean; onRevoke: () => void }) {
  const [open, setOpen] = useState(false)
  const dev = deviceOf(s.ua)
  const mark = (big: boolean) => <GlyphTile icon={dev.phone ? PhoneIcon : MonitorIcon} hue={s.current ? "blue" : "ink"} size={big ? "lg" : "md"} />
  const badge = s.current ? <Chip tone="brand">This browser</Chip> : null
  return (
    <li className="flex items-center gap-3 px-3 py-2.5" data-testid="session-row">
      {mark(false)}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium text-foreground">
          {s.user} <span className="font-normal text-muted-foreground">- {dev.label || "unknown device"}</span>
        </p>
        <p className="truncate text-xs text-muted-foreground"><span className="text-brand sm:hidden">{s.current && "This browser - "}</span>last seen {when(s.lastSeen)}{s.remember && " - remembered"}</p>
      </div>
      {badge && <span className="max-sm:hidden">{badge}</span>}
      <Button variant="ghost" size="icon-sm" onClick={() => setOpen(true)} aria-label={`Show details of session ${s.id}`} title="Device, dates, revoke">
        <Icon icon={ChevronRightIcon} size={14} />
      </Button>
      {open && (
        <DetailSheet title={`${s.user}, ${dev.label || "unknown device"}`} subtitle={`signed in ${when(s.created)}`} mark={mark(true)}
          badge={badge ?? undefined} onClose={() => setOpen(false)} testId="session-details">
          <DetailSection title="Session">
            <DetailList>
              <DetailRow k="User" v={s.user} kind="text" />
              <DetailRow k="Signed in" v={when(s.created)} kind="text" />
              <DetailRow k="Last seen" v={when(s.lastSeen)} kind="text" />
              <DetailRow k="Expires" v={when(s.expires)} kind="text" />
              <DetailRow k="Remembered" v={s.remember ? "yes, survives closing the browser" : "no, ends with the browser"} kind="text" />
              <DetailRow k="Id" v={s.id} />
            </DetailList>
          </DetailSection>
          {s.ua && (
            <DetailSection title="Device">
              <p className="well break-all px-3.5 py-3 font-mono text-xs text-muted-foreground">{s.ua}</p>
            </DetailSection>
          )}
          <DangerZone testId="session-danger" actions={[{ label: s.current ? "Sign out this browser" : "Revoke session", aria: `Revoke session ${s.id}`,
            icon: LogoutIcon, disabled: busy, onClick: () => { setOpen(false); onRevoke() } }]}>
            {s.current ? "This browser is signed out at once and goes back to the sign-in page." : "That device is signed out at its next request."}
          </DangerZone>
        </DetailSheet>
      )}
    </li>
  )
}
