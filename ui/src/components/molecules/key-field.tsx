import { useRef, useState } from "react"

import { Button } from "@/components/ui/button"
import { keyProblem, readKeyFiles } from "@/lib/accounts"
import { Icon, UploadIcon } from "@/lib/icons"

// KeyField takes SSH public keys: the .pub files of a computer, or their text
// pasted. A private key is refused here, before it leaves the browser.
export function KeyField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [error, setError] = useState("")

  async function pick(files: File[]) {
    if (files.length === 0) return
    const r = await readKeyFiles(files)
    setError(r.error)
    if (!r.error) onChange([value.trim(), r.text].filter(Boolean).join("\n"))
  }

  const problem = error || keyProblem(value)
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" className="rounded-lg" onClick={() => input.current?.click()}>
          <Icon icon={UploadIcon} size={14} /> Choose .pub file
        </Button>
        <span className="text-xs text-muted-foreground">or paste it below, one key per line</span>
        <input ref={input} type="file" accept=".pub" multiple className="hidden" aria-label="Public key file"
          onChange={(e) => {
            void pick([...(e.target.files ?? [])])
            e.target.value = ""
          }} />
      </div>
      <textarea rows={3} value={value} aria-label="Public keys" placeholder="ssh-ed25519 AAAA... you@laptop" spellCheck={false}
        onChange={(e) => {
          setError("")
          onChange(e.target.value)
        }}
        className="w-full rounded-lg border border-input bg-background px-3 py-2 font-mono text-xs break-all text-foreground outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50" />
      {problem ? (
        <p className="text-xs text-danger" role="alert">{problem}</p>
      ) : (
        <p className="text-xs text-muted-foreground">
          No key yet? Run <code className="font-mono">ssh-keygen -t ed25519</code> on your computer. The file to send ends in .pub; the one without it stays there.
        </p>
      )}
    </div>
  )
}
