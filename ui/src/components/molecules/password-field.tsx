import { useState } from "react"

import { Input } from "@/components/ui/input"
import { MIN_PASSWORD } from "@/lib/accounts"
import { EyeIcon, EyeOffIcon, Icon } from "@/lib/icons"

// PasswordField types a new password, or the current one, hidden until its eye
// is pressed.
export function PasswordField({ value, onChange, label, current }: { value: string; onChange: (v: string) => void; label: string; current?: boolean }) {
  const [show, setShow] = useState(false)
  return (
    <div className="flex flex-col gap-1">
      <div className="relative">
        <Input type={show ? "text" : "password"} value={value} aria-label={label} autoComplete={current ? "current-password" : "new-password"} maxLength={256}
          onChange={(e) => onChange(e.target.value)} className="rounded-lg pr-11" />
        <button type="button" aria-label={show ? "Hide password" : "Show password"} aria-pressed={show} onClick={() => setShow((s) => !s)}
          className="absolute top-1/2 right-1.5 inline-flex size-8 -translate-y-1/2 items-center justify-center rounded-md text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50">
          <Icon icon={show ? EyeOffIcon : EyeIcon} size={16} />
        </button>
      </div>
      {!current && <span className={value && value.length < MIN_PASSWORD ? "text-xs font-normal text-warning" : "text-xs font-normal text-muted-foreground"}>At least {MIN_PASSWORD} characters.</span>}
    </div>
  )
}
