import { lazy, Suspense, useEffect, useState } from "react"

import { NativeSelect } from "@/components/atoms/native-select"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Icon, TerminalIcon } from "@/lib/icons"
import type { Container } from "@/lib/types"

const TerminalScreen = lazy(() => import("@/components/molecules/terminal-screen"))

const SHELLS = [["", "Default shell"], ["bash", "bash"], ["sh", "sh"], ["zsh", "zsh"], ["ash", "ash"]] as const

// ContainerTerminal opens a shell in one of these containers. onOpen says
// whether one is open: leaving ends it, with what runs in it.
export function ContainerTerminal({ of, onOpen }: { of: Container[]; onOpen: (open: boolean) => void }) {
  const on = of.filter((c) => c.state === "running")
  const [name, setName] = useState(on[0]?.name ?? "")
  const [shell, setShell] = useState("")
  const [user, setUser] = useState("")
  const [open, setOpen] = useState<{ n: number; id: string; name: string; shell: string; user: string } | null>(null)
  const [why, setWhy] = useState("")
  const live = open !== null && !why
  useEffect(() => {
    onOpen(live)
    return () => onOpen(false)
  }, [live, onOpen])

  if (on.length === 0 && !open) return <p className="text-sm text-muted-foreground">A terminal needs a running container.</p>
  const picked = on.find((c) => c.name === name) ?? on[0]
  return (
    <div className="flex flex-col gap-3">
      <form
        className="flex flex-wrap items-center gap-2"
        onSubmit={(e) => {
          e.preventDefault()
          if (!picked) return
          setWhy("")
          setOpen({ n: (open?.n ?? 0) + 1, id: picked.id, name: picked.name, shell, user: user.trim() })
        }}
      >
        {of.length > 1 && (
          <NativeSelect aria-label="Container" className="w-40" value={picked?.name} disabled={live} onChange={(e) => setName(e.target.value)}>
            {on.map((c) => <option key={c.id} value={c.name}>{c.service || c.name}</option>)}
          </NativeSelect>
        )}
        <NativeSelect aria-label="Shell" className="w-36" value={shell} disabled={live} onChange={(e) => setShell(e.target.value)}>
          {SHELLS.map(([k, label]) => <option key={k} value={k}>{label}</option>)}
        </NativeSelect>
        <Input aria-label="User" placeholder="Default user" value={user} disabled={live} autoComplete="off" spellCheck={false} onChange={(e) => setUser(e.target.value)} className="h-8 w-36 rounded-lg text-xs" />
        {live ? (
          <Button type="button" size="sm" variant="outline" className="rounded-lg" onClick={() => setWhy("Closed.")}>Close terminal</Button>
        ) : (
          <Button type="submit" size="sm" className="rounded-lg" disabled={!picked}><Icon icon={TerminalIcon} size={14} /> {open ? "Open again" : "Open terminal"}</Button>
        )}
      </form>
      {why && <p className="text-sm text-muted-foreground" role="status">{why}</p>}
      {open && why !== "Closed." && (
        <Suspense fallback={<p className="text-xs text-muted-foreground">Opening the terminal...</p>}>
          <TerminalScreen key={open.n} id={open.id} shell={open.shell} user={open.user} label={`Terminal of ${open.name}`} onEnd={setWhy} />
        </Suspense>
      )}
      {!open && <p className="text-xs text-muted-foreground">It closes after 15 minutes without typing. Opening one is written to the activity list, what you type is not.</p>}
    </div>
  )
}
