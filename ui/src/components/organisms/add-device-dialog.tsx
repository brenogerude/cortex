import { useState } from "react"

import { SettingRow } from "@/components/molecules/setting-row"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select } from "@/components/ui/select"
import { inSubnet, routeChoices } from "@/lib/gateway"
import type { GatewayData } from "@/lib/types"

// AddDeviceDialog gives a route to a device that is not in the LAN devices
// list yet, by its address. listed names the device that already has an
// address, if any: the route then goes to it. onAdd answers whether it was
// applied; the dialog stays open when it was not.
export function AddDeviceDialog({ data, listed, onAdd, onClose }: {
  data: GatewayData
  listed: (ip: string) => string | undefined
  onAdd: (ip: string, name: string, vpn: string) => Promise<boolean>
  onClose: () => void
}) {
  const lan = data.lan?.address ?? ""
  const [name, setName] = useState("")
  const [ip, setIp] = useState("")
  const [via, setVia] = useState((data.vpns.find((v) => v.enabled) ?? data.vpns[0])?.id ?? "")
  const [busy, setBusy] = useState(false)
  const address = ip.trim()
  const ok = inSubnet(address, lan)
  const known = ok ? listed(address) : undefined
  const off = data.vpns.find((v) => v.id === via && !v.enabled)
  const add = async () => {
    setBusy(true)
    const done = await onAdd(address, name.trim(), via)
    setBusy(false)
    if (done) onClose()
  }
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Add a device</DialogTitle>
          <DialogDescription>
            Picks the way out for a device that is not in the list yet, before it connects. For one that is, use the menu on its row.
          </DialogDescription>
        </DialogHeader>
        <form id="add-device" className="flex flex-col gap-3" onSubmit={(e) => { e.preventDefault(); if (ok && !busy) void add() }}>
          <SettingRow label="Address" htmlFor="device-ip" hint="The route follows this address, so give the device a fixed IP once it connects.">
            <Input id="device-ip" value={ip} autoComplete="off" placeholder={lan.replace(/\.\d+\/\d+$/, ".20")} aria-invalid={address !== "" && !ok}
              onChange={(e) => setIp(e.target.value)} className="w-56 rounded-lg font-mono text-xs" />
          </SettingRow>
          <SettingRow label="Name" htmlFor="device-name" hint="Optional, shown until the device gives its own.">
            <Input id="device-name" value={name} autoComplete="off" placeholder="living-room-tv" onChange={(e) => setName(e.target.value)} className="w-56 rounded-lg" />
          </SettingRow>
          <SettingRow label="Goes out by" htmlFor="device-route">
            <Select id="device-route" value={via} onChange={setVia} className="w-56" options={routeChoices(data).filter((o) => o.value !== "")} />
          </SettingRow>
          {off && <p className="text-xs text-warning">{off.name} is off: the device goes out like the rest of the LAN until it is turned on.</p>}
          {known && <p className="text-xs text-warning" role="status">{address} is already in the list as {known}. This changes its route.</p>}
        </form>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button type="submit" form="add-device" disabled={busy || !ok}>{busy ? "Adding..." : "Add device"}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
