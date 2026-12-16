import { useState } from "react"

import { Input } from "@/components/ui/input"
import { toggled } from "@/lib/accounts"

export interface CheckItem {
  name: string
  note?: string
  locked?: string // why it cannot be changed here
}

// CheckList picks several names out of a list, with a search once it is long.
export function CheckList({ items, value, onChange, label }: { items: CheckItem[]; value: string[]; onChange: (v: string[]) => void; label: string }) {
  const [query, setQuery] = useState("")
  const shown = items.filter((i) => i.name.toLowerCase().includes(query.trim().toLowerCase()))
  return (
    <div className="flex flex-col gap-2">
      {items.length > 8 && (
        <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search" aria-label={`Search ${label}`} className="rounded-lg" />
      )}
      <ul className="max-h-60 divide-y divide-line overflow-y-auto well p-0" aria-label={label}>
        {shown.map((i) => (
          <li key={i.name}>
            <label className="flex items-start gap-2.5 px-3 py-2 text-sm">
              <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-[var(--primary)]" checked={value.includes(i.name)} disabled={!!i.locked}
                aria-label={i.name} onChange={(e) => onChange(toggled(value, i.name, e.target.checked))} />
              <span className="min-w-0">
                <span className="font-mono font-medium text-foreground">{i.name}</span>
                {(i.locked || i.note) && <span className="block text-xs text-muted-foreground">{i.locked || i.note}</span>}
              </span>
            </label>
          </li>
        ))}
        {shown.length === 0 && <li className="px-3 py-2 text-sm text-muted-foreground">Nothing matches.</li>}
      </ul>
    </div>
  )
}
