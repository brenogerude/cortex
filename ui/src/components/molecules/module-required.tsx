import { Link } from "react-router-dom"

import { MODULES } from "@/lib/node"

// ModuleRequired stands in for features a module provides when the picked
// node does not run it: it names the module, lists what it adds, and says
// how to get it, instead of an empty or failing view. reason "stopped": the
// module's daemon is installed but not running.
export function ModuleRequired({
  module,
  feature,
  reason = "missing",
}: {
  module: string
  feature?: string
  reason?: "missing" | "stopped"
}) {
  const m = MODULES[module]
  const name = m?.label ?? `${module} module`
  return (
    <div className="surface rounded-xl p-5 text-sm text-muted-foreground" data-testid="module-required" data-module={module}>
      <div className="flex items-center gap-2">
        <p className="font-medium text-foreground">{feature ? `${feature} needs the ${name}` : `Needs the ${name}`}</p>
        <span className="ml-auto rounded-md bg-muted px-1.5 py-0.5 text-2xs font-medium text-muted-foreground">{reason === "stopped" ? "Disabled" : "Missing"}</span>
      </div>
      <p className="mt-1">
        {reason === "stopped"
          ? "Its daemon is installed but stopped. Start it in "
          : "No node exports it. Join a node that has it on the "}
        {reason === "stopped" ? (
          <Link className="rounded-md text-brand underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50 hover:underline" to="/control-panel/services?filter=cortex">Services &gt; Cortex</Link>
        ) : (
          <Link className="rounded-md text-brand underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50 hover:underline" to="/control-panel/nodes">Nodes page</Link>
        )}
        {reason === "stopped" ? "." : ": Cortex detects its modules when it joins."}
      </p>
      {m && (
        <ul className="mt-3 grid list-disc gap-x-6 gap-y-0.5 pl-5 sm:grid-cols-2">
          {m.features.map((f) => <li key={f}>{f}</li>)}
        </ul>
      )}
    </div>
  )
}
