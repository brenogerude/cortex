import { Fragment, useEffect, useMemo, useRef, useState } from "react"
import { useNavigate } from "react-router-dom"

import { GlyphTile, type TileHue } from "@/components/atoms/glyph-tile"
import { Icon, SearchIcon, type IconGlyph } from "@/lib/icons"
import { search } from "@/lib/palette-search"
import { cn } from "@/lib/utils"

// An Item either scrolls to an element on this page (sel) or opens a route
// (to). hint is its group, icon and hue its tile, keywords the other words
// that should find it (see lib/palette-search).
export interface PaletteItem {
  name: string
  sel?: string
  to?: string
  hint?: string
  icon?: IconGlyph
  hue?: TileHue
  keywords?: string[]
  // disabled is why the item cannot open here; it is listed, dimmed, last.
  disabled?: string
}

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

// Highlight marks the first place the query appears in the name.
function Highlight({ text, query }: { text: string; query: string }) {
  const q = query.trim().toLowerCase()
  const at = q ? text.toLowerCase().indexOf(q) : -1
  if (at < 0) return <>{text}</>
  return (
    <>
      {text.slice(0, at)}
      <mark className="rounded-sm bg-transparent font-semibold text-foreground">{text.slice(at, at + q.length)}</mark>
      {text.slice(at + q.length)}
    </>
  )
}

function Kbd({ children }: { children: React.ReactNode }) {
  return (
    <kbd className="inline-grid min-w-5 place-items-center rounded-md border border-input bg-background px-1 py-0.5 font-mono text-2xs text-muted-foreground">
      {children}
    </kbd>
  )
}

// CommandPalette is the floating search overlay: Cmd/Ctrl-K or `/` opens it.
// Empty, it lists every item under its group; typed, it ranks the items by
// name, keyword and group (lib/palette-search) and says which keyword found
// a page whose name does not hold the query. Arrows + Enter or click
// select, Esc / backdrop closes.
export function CommandPalette({ items, placeholder = "Search..." }: { items: PaletteItem[]; placeholder?: string }) {
  const navigate = useNavigate()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const [active, setActive] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)

  const ranked = query.trim() !== ""
  // Ranked results put what can open first; the grouped list keeps order.
  const hits = useMemo(() => {
    const all = search(items, query)
    return ranked ? [...all.filter((h) => !h.item.disabled), ...all.filter((h) => h.item.disabled)] : all
  }, [query, items, ranked])
  const first = hits.findIndex((h) => !h.item.disabled)
  // step moves the selection to the next item that can open, or stays.
  const step = (from: number, dir: 1 | -1) => {
    for (let i = from + dir; i >= 0 && i < hits.length; i += dir) if (!hits[i].item.disabled) return i
    return from
  }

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
        setActive(-1)
      }
    }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [])

  useEffect(() => {
    if (open) inputRef.current?.focus()
  }, [open])

  // Keep the active row in view while arrowing through a long list.
  useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView?.({ block: "nearest" })
  }, [active])

  if (!open) return null
  const current = active < 0 || hits[active]?.item.disabled ? first : active

  function select(i: number) {
    const it = hits[i]?.item
    if (!it || it.disabled) return
    setOpen(false)
    if (it.to) navigate(it.to)
    else if (it.sel) flashTarget(it.sel)
  }

  function onInputKey(e: React.KeyboardEvent) {
    if (e.key === "Escape") setOpen(false)
    else if (e.key === "ArrowDown") {
      e.preventDefault()
      setActive(step(current, 1))
    } else if (e.key === "ArrowUp") {
      e.preventDefault()
      setActive(step(current, -1))
    } else if (e.key === "Enter") {
      e.preventDefault()
      select(current)
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center bg-foreground/25 pt-[12vh] backdrop-blur-sm"
      onClick={(e) => {
        if (e.target === e.currentTarget) setOpen(false)
      }}
    >
      <div role="dialog" aria-label="Search" className="surface flex w-[min(600px,92vw)] flex-col overflow-hidden rounded-2xl shadow-lift-hi">
        <div className="flex items-center gap-3 border-b border-line px-4 py-3.5">
          <Icon icon={SearchIcon} size={18} className="text-muted-foreground" />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value)
              setActive(-1)
            }}
            onKeyDown={onInputKey}
            type="text"
            placeholder={placeholder}
            autoComplete="off"
            spellCheck={false}
            className="flex-1 border-0 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground"
          />
          <Kbd>Esc</Kbd>
        </div>

        <div ref={listRef} className="max-h-[52vh] overflow-y-auto p-2">
          {hits.length === 0 && (
            <div className="px-4 py-10 text-center text-sm text-muted-foreground">
              Nothing matches &quot;{query.trim()}&quot;.
            </div>
          )}
          {ranked && hits.length > 0 && (
            <div className="px-2.5 pb-1 pt-1.5 text-2xs font-medium uppercase tracking-wider text-muted-foreground">Best matches</div>
          )}
          {hits.map(({ item: it, via }, i) => {
            const heading = !ranked && it.hint && it.hint !== hits[i - 1]?.item.hint
            const on = i === current && !it.disabled
            return (
              <Fragment key={it.to ?? it.sel}>
                {heading && (
                  <div className={cn("px-2.5 pb-1 text-2xs font-medium uppercase tracking-wider text-muted-foreground", i === 0 ? "pt-1.5" : "pt-3")}>
                    {it.hint}
                  </div>
                )}
                <button
                  type="button"
                  data-index={i}
                  aria-label={via ? `${it.name}, matches ${via}` : it.name}
                  onClick={() => select(i)}
                  aria-disabled={it.disabled ? true : undefined}
                  onMouseMove={() => !it.disabled && setActive(i)}
                  className={cn(
                    "flex w-full items-center gap-3 rounded-lg px-2.5 py-2 text-left outline-none transition-colors duration-100",
                    it.disabled ? "cursor-default opacity-55" : on ? "bg-accent" : "hover:bg-accent/60",
                  )}
                >
                  {it.icon ? (
                    <GlyphTile icon={it.icon} hue={it.hue ?? "ink"} size="md" />
                  ) : (
                    <span className="size-[22px] shrink-0" />
                  )}
                  <span className="flex min-w-0 flex-col">
                    <span className="truncate text-sm text-foreground">
                      <Highlight text={it.name} query={via ? "" : query} />
                    </span>
                    {(via || it.disabled) && (
                      <span className="truncate text-xs text-muted-foreground">
                        {via && <>Matches <span className="font-medium text-foreground/80">{via}</span></>}
                        {via && it.disabled && " - "}
                        {it.disabled}
                      </span>
                    )}
                  </span>
                  <span className="ml-auto flex shrink-0 items-center gap-2">
                    {ranked && it.hint && <span className="text-xs text-muted-foreground">{it.hint}</span>}
                    {on && <Kbd>Enter</Kbd>}
                  </span>
                </button>
              </Fragment>
            )
          })}
        </div>

        <div className="flex items-center gap-4 border-t border-line px-4 py-2.5 text-xs text-muted-foreground max-sm:hidden">
          <span className="flex items-center gap-1.5"><Kbd>Up</Kbd><Kbd>Down</Kbd> move</span>
          <span className="flex items-center gap-1.5"><Kbd>Enter</Kbd> open</span>
          <span className="flex items-center gap-1.5"><Kbd>Esc</Kbd> close</span>
          <span className="ml-auto">Try a protocol or tool, like SMB or cron</span>
        </div>
      </div>
    </div>
  )
}
