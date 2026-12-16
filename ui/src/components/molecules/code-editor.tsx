import { useEffect, useRef } from "react"
import { indentWithTab } from "@codemirror/commands"
import { yaml } from "@codemirror/lang-yaml"
import { lintGutter, setDiagnostics } from "@codemirror/lint"
import { EditorState } from "@codemirror/state"
import { EditorView, keymap } from "@codemirror/view"
import { basicSetup } from "codemirror"

const theme = EditorView.theme({
  "&": { height: "100%", fontSize: "12px", backgroundColor: "transparent" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "1.6" },
  ".cm-gutters": { backgroundColor: "transparent", border: "none", color: "var(--muted-foreground)" },
  ".cm-activeLine, .cm-activeLineGutter": { backgroundColor: "color-mix(in oklab, var(--muted) 60%, transparent)" },
})

// CodeEditor edits one text file. It is loaded only when an editor opens
// (lazy), since it is larger than the rest of a page. problem marks a line.
export default function CodeEditor({ value, onChange, label, lang, problem }: {
  value: string
  onChange: (v: string) => void
  label: string
  lang?: "yaml"
  problem?: { line: number; text: string }
}) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  const changed = useRef(onChange)
  useEffect(() => {
    changed.current = onChange
  }, [onChange])

  useEffect(() => {
    if (!host.current) return
    const v = new EditorView({
      parent: host.current,
      state: EditorState.create({
        extensions: [
          basicSetup, keymap.of([indentWithTab]), lintGutter(), theme, EditorView.lineWrapping,
          EditorView.contentAttributes.of({ "aria-label": label }),
          ...(lang === "yaml" ? [yaml()] : []),
          EditorView.updateListener.of((u) => u.docChanged && changed.current(u.state.doc.toString())),
        ],
      }),
    })
    view.current = v
    return () => v.destroy()
  }, [label, lang])

  // A value from outside (another version, an uploaded file) replaces the
  // text; what was just typed is already there.
  useEffect(() => {
    const v = view.current
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } })
  }, [value, label, lang])

  useEffect(() => {
    const v = view.current
    if (!v) return
    const line = problem && problem.line <= v.state.doc.lines ? v.state.doc.line(problem.line) : null
    v.dispatch(setDiagnostics(v.state, line && problem ? [{ from: line.from, to: line.to, severity: "error", message: problem.text }] : []))
  }, [problem, value])

  return <div ref={host} className="h-full overflow-hidden" />
}
