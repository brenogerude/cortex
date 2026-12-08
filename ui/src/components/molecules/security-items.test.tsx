import { describe, expect, it } from "vitest"

import { certLook, deviceOf } from "./security-items"

const NOW = Date.parse("2026-12-08T00:00:00Z")
const cert = (notAfter: string) => ({ subject: "CN=cortex", dnsNames: [], ips: [], notAfter, sha256: "ab", selfMade: true })

describe("certLook", () => {
  const cases = [
    { given: "a certificate valid for a year", when: "read", then: "plain, days left", notAfter: "2027-12-08T00:00:00Z", tone: "ok", label: "Valid 365 days" },
    { given: "a certificate in its last month", when: "read", then: "a warning", notAfter: "2026-12-28T00:00:00Z", tone: "warn", label: "Expires in 20 days" },
    { given: "a certificate in its last week", when: "read", then: "bad", notAfter: "2026-12-09T00:00:00Z", tone: "bad", label: "Expires in 1 day" },
    { given: "an expired certificate", when: "read", then: "bad, expired", notAfter: "2026-12-01T00:00:00Z", tone: "bad", label: "Expired" },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ notAfter, tone, label }) => {
    const look = certLook(cert(notAfter), NOW)
    expect(look.tone).toBe(tone)
    expect(look.label).toBe(label)
  })
})

describe("deviceOf", () => {
  const cases = [
    { given: "Firefox on a Mac", when: "named", then: "browser on system, not a phone",
      ua: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14.5; rv:133.0) Gecko/20100101 Firefox/133.0", label: "Firefox on macOS", phone: false },
    { given: "Safari on an iPhone", when: "named", then: "a phone",
      ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", label: "Safari on iOS", phone: true },
    { given: "Edge on Windows", when: "named", then: "Edge, not Chrome",
      ua: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36 Edg/131.0", label: "Edge on Windows", phone: false },
    { given: "an unknown client", when: "named", then: "the raw agent",
      ua: "curl/8.5", label: "curl/8.5", phone: false },
  ]
  it.each(cases)("GIVEN $given: WHEN $when -> THEN $then", ({ ua, label, phone }) => {
    expect(deviceOf(ua)).toEqual({ label, phone })
  })
})
