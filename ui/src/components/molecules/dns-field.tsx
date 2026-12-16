import { useEffect, useState } from "react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { getDnsServers } from "@/lib/api"
import { ChevronDownIcon, CloseIcon, Icon } from "@/lib/icons"
import type { DnsServer } from "@/lib/types"

const PUBLIC = [
  { name: "Google", address: "8.8.8.8" },
  { name: "Cloudflare", address: "1.1.1.1" },
  { name: "Quad9", address: "9.9.9.9" },
]

const ITEM =
  "flex w-full flex-col rounded-lg px-2.5 py-1.5 text-left text-sm outline-none transition-colors hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-60"

// DnsField picks the DNS servers of the LAN: typed addresses, or one from the
// list, which holds what answers DNS on this machine and some public ones. A
// container is kept by name (onContainer), so Cortex can follow its address;
// containers are off while the router does not answer DNS itself.
export function DnsField({ id, value, container, containers, onValue, onContainer }: {
  id: string
  value: string
  container: string
  containers: boolean
  onValue: (v: string) => void
  onContainer: (name: string) => void
}) {
  const [open, setOpen] = useState(false)
  const [found, setFound] = useState<DnsServer[] | null>(null)
  const [error, setError] = useState("")

  useEffect(() => {
    if (!open) return
    let on = true
    getDnsServers().then(
      (s) => { if (on) { setFound(s); setError("") } },
      (e: unknown) => { if (on) setError(e instanceof Error ? e.message : String(e)) },
    )
    return () => { on = false }
  }, [open])

  function pick(s: { address: string; name: string; container?: boolean }) {
    setOpen(false)
    if (s.container) return onContainer(s.name)
    onContainer("")
    onValue(s.address)
  }

  return (
    <div className="flex w-56 items-center gap-1">
      {container ? (
        <div className="flex h-control min-w-0 flex-1 items-center justify-between rounded-lg border border-input bg-card pl-2.5 pr-1 text-sm">
          <span className="truncate" data-testid="dns-container">{container}</span>
          <Button type="button" variant="ghost" size="icon" className="size-6 rounded-md pointer-coarse:size-8" aria-label={`Stop using ${container}`} onClick={() => onContainer("")}>
            <Icon icon={CloseIcon} size={14} />
          </Button>
        </div>
      ) : (
        <Input id={id} value={value} onChange={(e) => onValue(e.target.value)} className="min-w-0 flex-1 rounded-lg font-mono text-xs" />
      )}
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger render={<Button type="button" variant="outline" size="icon" aria-label="Choose a DNS server" />}>
          <Icon icon={ChevronDownIcon} size={16} />
        </PopoverTrigger>
        <PopoverContent align="end" className="max-h-80 w-72 gap-0.5 overflow-y-auto p-1">
          <p className="px-2.5 pb-0.5 pt-1.5 text-xs text-muted-foreground">On this server</p>
          {error ? <p className="px-2.5 py-1.5 text-danger" role="alert">{error}</p>
            : !found ? <p className="px-2.5 py-1.5 text-muted-foreground">Looking for DNS servers...</p>
            : found.length === 0 ? <p className="px-2.5 py-1.5 text-muted-foreground">None found. A container shows here once it runs with port 53.</p>
            : found.map((s) => {
              const why = s.problem || (s.container && !containers ? "needs \"Answer DNS on the router\"" : "")
              return (
                <button key={`${s.name} ${s.address}`} type="button" className={ITEM} disabled={why !== ""} onClick={() => pick(s)}>
                  <span className="flex w-full items-baseline justify-between gap-2">
                    <span className="truncate">{s.name}</span>
                    <span className="font-mono text-xs text-muted-foreground">{s.address}</span>
                  </span>
                  <span className={why ? "text-xs text-warning" : "text-xs text-muted-foreground"}>
                    {why ? `Cannot be used: ${why}` : s.container ? "Container, answers DNS" : "Answers DNS"}
                  </span>
                </button>
              )
            })}
          <p className="px-2.5 pb-0.5 pt-2 text-xs text-muted-foreground">Public</p>
          {PUBLIC.map((s) => (
            <button key={s.address} type="button" className={ITEM} onClick={() => pick(s)}>
              <span className="flex w-full items-baseline justify-between gap-2">
                {s.name}<span className="font-mono text-xs text-muted-foreground">{s.address}</span>
              </span>
            </button>
          ))}
        </PopoverContent>
      </Popover>
    </div>
  )
}
