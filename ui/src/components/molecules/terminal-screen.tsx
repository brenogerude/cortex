import { useEffect, useRef } from "react"
import { FitAddon } from "@xterm/addon-fit"
import { Terminal } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"

import { openTerminal } from "@/lib/api"

// TerminalScreen is one open shell, from mount to unmount. Loaded only when
// a terminal opens (lazy). It is dark in both themes, as the colors programs
// print expect.
export default function TerminalScreen({ id, shell, user, label, onEnd }: {
  id: string
  shell: string
  user: string
  label: string
  onEnd: (why: string) => void
}) {
  const host = useRef<HTMLDivElement>(null)
  const ended = useRef(onEnd)
  useEffect(() => {
    ended.current = onEnd
  }, [onEnd])

  useEffect(() => {
    if (!host.current) return
    const term = new Terminal({
      fontFamily: getComputedStyle(host.current).fontFamily, fontSize: 13, cursorBlink: true, scrollback: 5000,
      theme: { background: "#15181d", foreground: "#e6e8eb" },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(host.current)
    term.textarea?.setAttribute("aria-label", label)
    fit.fit()
    const link = openTerminal(id, { shell, user, cols: term.cols, rows: term.rows }, {
      onData: (b) => term.write(b),
      onEnd: (why) => {
        term.options.disableStdin = true
        term.options.cursorBlink = false
        ended.current(why)
      },
    })
    term.onData(link.type)
    term.onResize((s) => link.resize(s.cols, s.rows))
    const watch = new ResizeObserver(() => fit.fit())
    watch.observe(host.current)
    term.focus()
    return () => {
      watch.disconnect()
      link.close()
      term.dispose()
    }
  }, [id, shell, user, label])

  return <div ref={host} className="h-[calc(100vh-22rem)] min-h-72 overflow-hidden rounded-lg bg-[#15181d] p-2 font-mono" data-testid="terminal" />
}
