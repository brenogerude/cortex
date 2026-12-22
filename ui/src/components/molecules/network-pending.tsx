import { Panel } from "@/components/atoms/panel"
import type { PendingChange } from "@/lib/types"

// NetworkPending shows a network change for the moments it takes to settle.
// left is the seconds until the server undoes it, byName its .local address.
export function NetworkPending({ pending, lost, left, byName }: { pending: PendingChange; lost: boolean; left: number; byName?: string }) {
  return (
    <Panel className={`border ${lost ? "border-warning/25 bg-warning/5" : "border-line"}`} data-testid="pending-banner" role="status">
      <p className="text-sm font-medium text-foreground">{lost ? "This page lost the server" : "Applying"}: {pending.summary}</p>
      <p className="text-xs text-muted-foreground">
        {lost
          ? <>The old settings come back by themselves in <span className="num">{left}</span>s.{byName && <> If the server only changed address, open <a href={byName} className="rounded-md font-mono text-brand underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50">{byName}</a> and the change stays.</>}</>
          : "Checking that the server is still within reach."}
      </p>
    </Panel>
  )
}
