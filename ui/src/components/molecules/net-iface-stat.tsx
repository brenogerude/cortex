import { Icon, ArrowDownIcon, ArrowUpIcon } from "@/lib/icons"

import { formatBps } from "@/lib/format"

// NetIfaceStat shows one interface's current download (rx) and upload (tx) rate.
export function NetIfaceStat({
  iface,
  rxBps,
  txBps,
}: {
  iface: string
  rxBps: number
  txBps: number
}) {
  return (
    <div className="flex items-center gap-3 text-sm">
      <span className="font-medium text-foreground">{iface}</span>
      <span className="ml-auto flex items-center gap-1 num whitespace-nowrap text-muted-foreground">
        <Icon icon={ArrowDownIcon} size={14} className="text-success" />
        {formatBps(rxBps)}
      </span>
      <span className="flex items-center gap-1 num whitespace-nowrap text-muted-foreground">
        <Icon icon={ArrowUpIcon} size={14} className="text-brand" />
        {formatBps(txBps)}
      </span>
    </div>
  )
}
