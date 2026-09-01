import { useState } from "react"

import { cn } from "@/lib/utils"

const MAX_LENGTH = 40

// InlineEdit shows a value as text; a click turns it into an input. Enter or
// blur saves, Escape cancels. onSave throws to reject the value: the input
// stays open with the typed text so the user can fix it.
export function InlineEdit({
  value,
  onSave,
  label,
  className,
}: {
  value: string
  onSave: (next: string) => Promise<void>
  label: string
  className?: string
}) {
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState(value)
  const [saving, setSaving] = useState(false)

  async function commit() {
    const next = draft.trim()
    if (next === value || next === "") {
      setEditing(false)
      setDraft(value)
      return
    }
    setSaving(true)
    try {
      await onSave(next)
      setEditing(false)
    } catch {
      // the caller already reported the error; keep the input open
    } finally {
      setSaving(false)
    }
  }

  if (!editing) {
    return (
      <button
        type="button"
        title={`Rename ${value}`}
        aria-label={`Rename ${label}`}
        onClick={() => {
          setDraft(value)
          setEditing(true)
        }}
        className={cn(
          "max-w-full truncate rounded-md text-left underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50",
          className,
        )}
      >
        {value}
      </button>
    )
  }
  return (
    <input
      autoFocus
      aria-label={`New name for ${label}`}
      value={draft}
      maxLength={MAX_LENGTH}
      disabled={saving}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") {
          e.preventDefault()
          void commit()
        } else if (e.key === "Escape") {
          setDraft(value)
          setEditing(false)
        }
      }}
      className={cn(
        "w-full min-w-0 rounded-md border border-input bg-background px-1.5 py-0.5 text-foreground outline-none focus-visible:border-ring",
        className,
      )}
    />
  )
}
