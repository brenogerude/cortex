import { useEffect, useMemo, useRef, useState } from "react"

interface Item {
  name: string
  sel: string
}

// Dashboard jump targets; ids live on the dashboard zone wrappers.
const SECTIONS: Item[] = [
  { name: "Resources", sel: "#zone-resources" },
  { name: "Storage", sel: "#zone-storage" },
]

// flashTarget scrolls the selected element into view and fires the one-shot
// focus ring (anim-flash re-triggered via reflow).
function flashTarget(sel: string) {
  const el = document.querySelector(sel)
  if (!el) return
  el.scrollIntoView({ behavior: "smooth", block: "center" })
  el.classList.remove("anim-flash")
  void (el as HTMLElement).offsetWidth
  el.classList.add("anim-flash")
}

// CommandPalette is the floating jump overlay: `/` or Cmd/Ctrl-K opens, substring
// filter over the dashboard sections, arrows + Enter or click select, Esc / backdrop
// closes. No new deps - plain React state.
export function CommandPalette() {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const [active, setActive] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase()
    return q ? SECTIONS.filter((it) => it.name.toLowerCase().includes(q)) : SECTIONS
  }, [query])

  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      const el = document.activeElement
      const typing =
        el instanceof HTMLElement &&
        (el.tagName === "INPUT" ||
          el.tagName === "TEXTAREA" ||
          el.isContentEditable)
      if ((e.key === "k" && (e.metaKey || e.ctrlKey)) || (e.key === "/" && !typing)) {
        e.preventDefault()
        setOpen((o) => !o)
        setQuery("")
        setActive(0)
      }
    }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [])

  useEffect(() => {
    if (open) inputRef.current?.focus()
  }, [open])

  if (!open) return null

  function select(i: number) {
    const it = filtered[i]
    if (!it) return
    setOpen(false)
    flashTarget(it.sel)
  }

  function onInputKey(e: React.KeyboardEvent) {
    if (e.key === "Escape") setOpen(false)
    else if (e.key === "ArrowDown") {
      e.preventDefault()
      setActive((a) => Math.min(filtered.length - 1, a + 1))
    } else if (e.key === "ArrowUp") {
      e.preventDefault()
      setActive((a) => Math.max(0, a - 1))
    } else if (e.key === "Enter") {
      e.preventDefault()
      select(active)
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-foreground/25 pt-[14vh] backdrop-blur-sm"
      onClick={(e) => {
        if (e.target === e.currentTarget) setOpen(false)
      }}
    >
      <div className="surface w-[min(520px,92vw)] overflow-hidden rounded-xl shadow-lift-hi">
        <div className="flex items-center gap-2.5 border-b border-line px-3.5 py-3">
          <span className="font-mono font-medium text-brand">&gt;</span>
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(0)
            }}
            onKeyDown={onInputKey}
            type="text"
            placeholder="Jump to section..."
            autoComplete="off"
            spellCheck={false}
            className="flex-1 border-0 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground"
          />
          <kbd className="rounded-md border border-input px-1.5 py-0.5 font-mono text-2xs text-muted-foreground">
            Esc
          </kbd>
        </div>
        <div className="max-h-[46vh] overflow-y-auto p-1.5">
          {filtered.length === 0 && (
            <div className="p-4 text-center text-xs text-muted-foreground">
              No match
            </div>
          )}
          {filtered.map((it, i) => (
            <button
              key={it.sel}
              type="button"
              onClick={() => select(i)}
              onMouseEnter={() => setActive(i)}
              className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50 ${
                i === active ? "bg-brand-soft" : ""
              }`}
            >
              <span className="w-4 text-center font-mono text-xs text-brand">
                &gt;
              </span>
              <span
                className={`text-sm ${i === active ? "text-brand" : "text-foreground"}`}
              >
                {it.name}
              </span>
              <span className="ml-auto text-2xs font-medium text-muted-foreground">
                Section
              </span>
            </button>
          ))}
        </div>
      </div>
    </div>
  )
}
