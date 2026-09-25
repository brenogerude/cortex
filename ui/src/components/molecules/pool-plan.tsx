import { useEffect, useState } from "react"

import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { copyText } from "@/lib/clipboard"
import { Icon, AlertIcon, CheckIcon, CopyIcon } from "@/lib/icons"
import type { PoolResult } from "@/lib/types"
import { cn } from "@/lib/utils"

// Banner is a prominent warning block. "danger" is for data loss and long
// conversions; "warn" for caveats the user should still read.
export function Banner({ tone, title, items }: { tone: "warn" | "danger"; title: string; items: string[] }) {
  if (items.length === 0) return null
  return (
    <div
      role="alert"
      data-testid={`banner-${tone}`}
      className={cn(
        "flex gap-2.5 rounded-lg border p-3 text-sm",
        tone === "danger" ? "border-danger/25 bg-danger/5 text-danger" : "border-warning/25 bg-warning/5 text-warning",
      )}
    >
      <Icon icon={AlertIcon} size={16} className="mt-0.5 shrink-0" />
      <div className="flex flex-col gap-1">
        <p className="font-medium">{title}</p>
        <ul className="list-disc space-y-0.5 pl-4 text-foreground">
          {items.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      </div>
    </div>
  )
}

// PlanView lists the exact commands a pool action runs, in order. After a real
// run each step shows done or its error and output.
export function PlanView({ plan }: { plan: PoolResult }) {
  return (
    <ol className="flex flex-col gap-1.5" data-testid="pool-plan">
      {plan.steps.map((s, i) => (
        <li key={i} className="well px-3 py-2.5 text-xs">
          <div className="flex items-baseline justify-between gap-2">
            <span className="text-muted-foreground">
              {i + 1}. {s.note}
            </span>
            {!plan.dryRun && (
              <span className={cn("shrink-0 font-medium", s.error ? "text-danger" : s.done ? "text-success" : "text-muted-foreground")}>
                {s.error ? "Failed" : s.done ? "Done" : "Not run"}
              </span>
            )}
          </div>
          {s.argv?.length > 0 && <code className="mt-0.5 block break-all font-mono text-foreground">{s.argv.join(" ")}</code>}
          {(s.error || s.output) && !plan.dryRun && (
            <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap font-mono text-2xs text-muted-foreground">
              {[s.output, s.error].filter(Boolean).join("\n")}
            </pre>
          )}
        </li>
      ))}
    </ol>
  )
}

// ConfirmField asks for the pool name to be typed before a real run. The name
// is a copy button so it can be pasted instead of typed; the match stays exact.
export function ConfirmField({ name, value, onChange }: { name: string; value: string; onChange: (v: string) => void }) {
  const [copied, setCopied] = useState<"idle" | "ok" | "fail">("idle")

  useEffect(() => {
    if (copied === "idle") return
    const t = setTimeout(() => setCopied("idle"), 1500)
    return () => clearTimeout(t)
  }, [copied])

  async function copy() {
    setCopied((await copyText(name)) ? "ok" : "fail")
  }

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center gap-1.5 text-sm">
        <Label htmlFor="pool-confirm">Type</Label>
        <button
          type="button"
          onClick={copy}
          title="Click to copy"
          aria-label={`Copy ${name}`}
          data-testid="copy-pool-name"
          className={cn(
            "inline-flex items-center gap-1.5 rounded-lg border px-2 py-0.5 font-mono text-sm font-medium transition-colors outline-none focus-visible:ring-3 focus-visible:ring-ring/50",
            copied === "ok" ? "border-success/25 bg-success/5 text-success" : "border-input bg-muted/40 text-foreground hover:border-ring",
          )}
        >
          {name}
          <Icon icon={copied === "ok" ? CheckIcon : CopyIcon} size={13} />
        </button>
        <Label htmlFor="pool-confirm">to confirm</Label>
        <span role="status" aria-live="polite" className={cn("text-xs", copied === "fail" ? "text-danger" : "text-success")}>
          {copied === "ok" ? "Copied!" : copied === "fail" ? "Copy failed, type it instead" : ""}
        </span>
      </div>
      <Input
        id="pool-confirm"
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder="Paste or type the name"
        className="rounded-lg font-mono"
      />
    </div>
  )
}
