import { useEffect, useState } from "react"
import type { FormEvent } from "react"
import { MotionDiv } from "@/lib/motion"
import {
  Icon,
  AlertCircleIcon,
  EyeIcon,
  EyeOffIcon,
  LockIcon,
  UserIcon,
} from "@/lib/icons"

import { CortexMark } from "@/components/atoms/cortex-mark"
import { Button } from "@/components/ui/button"
import { Panel } from "@/components/atoms/panel"
import { SynapseField } from "@/components/atoms/synapse-field"
import { Input } from "@/components/ui/input"
import { RateLimitError } from "@/lib/api"

// LoginForm gates the dashboard. It calls the injected onSubmit (which checks
// the system account server-side) and shows an inline error on failure. A
// RateLimitError from onSubmit locks the form for the wait it names.
export function LoginForm({
  onSubmit,
}: {
  onSubmit: (user: string, pass: string, remember: boolean) => Promise<boolean>
}) {
  const [user, setUser] = useState("")
  const [pass, setPass] = useState("")
  const [show, setShow] = useState(false)
  const [remember, setRemember] = useState(true)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  const [wait, setWait] = useState(0)

  // One tick per second while locked out; the message counts down with it.
  useEffect(() => {
    if (wait <= 0) return
    const t = setTimeout(() => setWait((w) => w - 1), 1000)
    return () => clearTimeout(t)
  }, [wait])

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (wait > 0) return
    setBusy(true)
    setError("")
    let ok = false
    try {
      ok = await onSubmit(user, pass, remember)
    } catch (err) {
      if (err instanceof RateLimitError) {
        setBusy(false)
        setWait(err.retryAfter)
        return
      }
    }
    setBusy(false)
    if (!ok) setError("Incorrect credentials, or account not permitted.")
  }

  return (
    <div className="relative isolate flex min-h-svh items-center justify-center overflow-hidden p-6">
      <SynapseField />
      <MotionDiv
        initial={{ opacity: 0, y: 16, scale: 0.98 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        transition={{ type: "spring", stiffness: 300, damping: 28 }}
        className="relative z-10 w-full max-w-sm"
      >
        <Panel className="flex flex-col gap-6">
          <div className="flex flex-col items-center gap-3 text-center">
            <CortexMark size={48} live />
            <h1 className="font-heading text-xl font-medium text-foreground">
              Cortex
            </h1>
          </div>

          <form onSubmit={submit} className="flex flex-col gap-3">
            <div className="relative">
              <Icon
                icon={UserIcon}
                size={16}
                className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted-foreground"
              />
              <Input
                placeholder="Username"
                aria-label="Username"
                autoComplete="username"
                value={user}
                onChange={(e) => setUser(e.target.value)}
                className="h-11 rounded-lg pl-9"
              />
            </div>
            <div className="relative">
              <Icon
                icon={LockIcon}
                size={16}
                className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted-foreground"
              />
              <Input
                type={show ? "text" : "password"}
                placeholder="Password"
                aria-label="Password"
                autoComplete="current-password"
                value={pass}
                onChange={(e) => setPass(e.target.value)}
                className="h-11 rounded-lg pr-10 pl-9"
              />
              <button
                type="button"
                aria-label={show ? "Hide password" : "Show password"}
                aria-pressed={show}
                onClick={() => setShow((s) => !s)}
                className="absolute top-1/2 right-1.5 inline-flex size-8 -translate-y-1/2 items-center justify-center rounded-md text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
              >
                <Icon icon={show ? EyeOffIcon : EyeIcon} size={16} />
              </button>
            </div>
            <label className="flex items-center gap-2 text-sm text-muted-foreground">
              <input
                type="checkbox"
                checked={remember}
                onChange={(e) => setRemember(e.target.checked)}
                className="size-4 accent-[var(--primary)]"
              />
              Keep me signed in for 30 days
            </label>
            {wait > 0 && (
              <p role="alert" className="flex items-center gap-1.5 text-sm text-danger">
                <Icon icon={AlertCircleIcon} size={15} />
                Too many attempts. Try again in {wait} s.
              </p>
            )}
            {error && wait <= 0 && (
              <p className="flex items-center gap-1.5 text-sm text-danger">
                <Icon icon={AlertCircleIcon} size={15} />
                {error}
              </p>
            )}
            <Button
              type="submit"
              disabled={busy || wait > 0}
              className="mt-1 h-11 rounded-lg text-base"
            >
              {busy ? "Signing in..." : "Sign in"}
            </Button>
          </form>
        </Panel>
      </MotionDiv>
    </div>
  )
}
