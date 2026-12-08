import { fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { SecurityData } from "@/lib/api"

const getSecurity = vi.fn()
const saveSecurity = vi.fn()
const uploadCertificate = vi.fn()
const removeCertificate = vi.fn()
const revokeSession = vi.fn()
vi.mock("@/lib/api", () => ({
  getSecurity: () => getSecurity(),
  saveSecurity: (...a: unknown[]) => saveSecurity(...a),
  uploadCertificate: (...a: unknown[]) => uploadCertificate(...a),
  removeCertificate: () => removeCertificate(),
  revokeSession: (...a: unknown[]) => revokeSession(...a),
}))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SecurityPage } from "./security-page"

const data: SecurityData = {
  settings: { mode: "auto", trustedProxies: [] },
  cert: {
    subject: "CN=cortex", dnsNames: ["cortex.local"], ips: ["10.0.0.5"], notAfter: "2027-12-01T00:00:00Z",
    sha256: "ab12cd34", selfMade: true,
  },
  sessions: [
    { id: "aaaaaaaaaaaa", user: "alice", created: "2026-12-01T10:00:00Z", lastSeen: "2026-12-06T10:00:00Z",
      expires: "2026-12-08T10:00:00Z", remember: false, ua: "Firefox", current: true },
    { id: "bbbbbbbbbbbb", user: "alice", created: "2026-11-30T10:00:00Z", lastSeen: "2026-12-02T10:00:00Z",
      expires: "2026-12-07T10:00:00Z", remember: true, ua: "Safari", current: false },
  ],
}

const onLogoutAll = vi.fn()

async function loaded() {
  render(<SecurityPage user="alice" onLogoutAll={onLogoutAll} />)
  await waitFor(() => expect(screen.getAllByTestId("session-row")).toHaveLength(2))
}

function confirmWith(action: string) {
  fireEvent.click(within(screen.getByTestId("security-confirm")).getByRole("button", { name: action }))
}

type Case = { given: string; when: string; then: string; act: () => Promise<void> | void; check: () => Promise<void> | void }

const cases: Case[] = [
  {
    given: "the automatic mode", when: "loaded", then: "the mode, the certificate and the signed-in user show",
    act: () => {},
    check: () => {
      expect((screen.getByLabelText("Automatic certificate") as HTMLInputElement).checked).toBe(true)
      expect(screen.getByTestId("cert-info").textContent).toContain("ab12cd34")
      expect(screen.getByTestId("sessions-card").textContent).toContain("Signed in as alice")
    },
  },
  {
    given: "a trusted proxy", when: "proxy mode is applied and confirmed", then: "the settings are saved",
    act: () => {
      fireEvent.click(screen.getByLabelText("Behind a reverse proxy"))
      fireEvent.change(screen.getByLabelText("Trusted proxies"), { target: { value: "10.0.0.1\n" } })
      fireEvent.click(screen.getByRole("button", { name: "Apply" }))
      expect(saveSecurity).not.toHaveBeenCalled()
      confirmWith("Switch mode")
    },
    check: async () => {
      await waitFor(() => expect(saveSecurity).toHaveBeenCalledWith({ mode: "proxy", trustedProxies: ["10.0.0.1"] }))
    },
  },
  {
    given: "a certificate and key", when: "uploaded and confirmed", then: "both are sent",
    act: () => {
      fireEvent.click(screen.getByLabelText("Custom certificate"))
      fireEvent.change(screen.getByLabelText("Certificate PEM"), { target: { value: "CERT" } })
      fireEvent.change(screen.getByLabelText("Private key PEM"), { target: { value: "KEY" } })
      fireEvent.click(screen.getByRole("button", { name: "Upload certificate" }))
      confirmWith("Upload certificate")
    },
    check: async () => {
      await waitFor(() => expect(uploadCertificate).toHaveBeenCalledWith("CERT", "KEY"))
    },
  },
  {
    given: "another session", when: "revoked from its side sheet and confirmed", then: "it is revoked and the list reloads",
    act: async () => {
      fireEvent.click(screen.getByLabelText("Show details of session bbbbbbbbbbbb"))
      fireEvent.click(await screen.findByLabelText("Revoke session bbbbbbbbbbbb"))
      confirmWith("Revoke session")
    },
    check: async () => {
      await waitFor(() => expect(revokeSession).toHaveBeenCalledWith("bbbbbbbbbbbb"))
      await waitFor(() => expect(getSecurity).toHaveBeenCalledTimes(2))
    },
  },
  {
    given: "a signed-in user", when: "signing out everywhere is confirmed", then: "every session is signed out",
    act: () => {
      fireEvent.click(screen.getByRole("button", { name: "Sign out everywhere" }))
      confirmWith("Sign out everywhere")
    },
    check: async () => {
      await waitFor(() => expect(onLogoutAll).toHaveBeenCalledTimes(1))
    },
  },
]

describe("SecurityPage", () => {
  beforeEach(() => {
    getSecurity.mockReset().mockResolvedValue(data)
    saveSecurity.mockReset().mockResolvedValue({ ...data, settings: { mode: "proxy", trustedProxies: ["10.0.0.1/32"] } })
    uploadCertificate.mockReset().mockResolvedValue({ ...data, settings: { mode: "custom", trustedProxies: [] } })
    removeCertificate.mockReset().mockResolvedValue(data)
    revokeSession.mockReset().mockResolvedValue(undefined)
    onLogoutAll.mockReset().mockResolvedValue(undefined)
  })

  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", async ({ act, check }) => {
    await loaded()
    await act()
    await check()
  })
})
