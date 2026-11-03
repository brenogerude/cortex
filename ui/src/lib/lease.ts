// DHCP lease helpers for the LAN pages: the lease times offered and where a
// device given a fixed IP still is until it renews.

// leaseChoices are the DHCP lease times offered, plus the stored one when it
// is none of them (set before, or by hand), so the select never hides it.
export function leaseChoices(current?: number): [number, string][] {
  const base: [number, string][] = [[15, "15 minutes"], [60, "1 hour"], [240, "4 hours"], [720, "12 hours (default)"], [1440, "24 hours"]]
  if (current && !base.some(([m]) => m === current)) base.push([current, `${current} minutes`])
  return base.sort((a, b) => a[0] - b[0])
}

// pendingNote says where a device given a fixed IP still is and when it moves:
// devices ask for an address again at half their lease, or when they reconnect.
export function pendingNote(currentIp: string, renewAt: string | undefined, now: Date): string {
  const at = renewAt ? new Date(renewAt) : null
  const when = !at || Number.isNaN(at.getTime()) ? "when it renews"
    : at.getTime() - now.getTime() < 60_000 ? "any moment"
    : `around ${at.toTimeString().slice(0, 5)}`
  return `still on ${currentIp}, moves ${when}; reconnect it (Wi-Fi off and on, or the cable) to move now`
}
