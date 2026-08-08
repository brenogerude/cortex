import { useCallback, useEffect, useState } from "react"

import * as api from "@/lib/api"
import type { ModulesData, ResourceSnapshot, State } from "@/lib/types"

export type Auth = "loading" | "in" | "out"

// useCortex owns the app's data lifecycle: probe auth, subscribe to the
// single multiplexed event stream while signed in, and expose
// login/logout/refresh actions. It is the sole owner of the app's one
// EventSource; the latest telemetry snapshot is returned alongside state so
// TelemetryProvider can consume it without opening its own stream.
export function useCortex() {
  const [state, setState] = useState<State | null>(null)
  const [telemetry, setTelemetry] = useState<ResourceSnapshot | null>(null)
  const [modules, setModules] = useState<ModulesData | null>(null)
  const [auth, setAuth] = useState<Auth>("loading")
  const [user, setUser] = useState<string | null>(null)

  // Any 401 outside the login call means the session is gone (expired, or
  // revoked by "Sign out everywhere"): drop to the signed-out state.
  useEffect(
    () =>
      api.onUnauthorized(() => {
        setUser(null)
        setAuth("out")
      }),
    [],
  )

  // Initial auth probe (who is signed in) + snapshot.
  useEffect(() => {
    let alive = true
    api
      .me()
      .then(async (m) => {
        if (!alive) return
        if (m === null) {
          setAuth("out")
          return
        }
        const s = await api.getState()
        if (!alive) return
        if (s === null) {
          setAuth("out")
        } else {
          setUser(m.user)
          setState(s)
          setAuth("in")
        }
      })
      .catch(() => alive && setAuth("out"))
    return () => {
      alive = false
    }
  }, [])

  // Live push while signed in; drops to the login screen if the stream reports
  // the session is gone.
  useEffect(() => {
    if (auth !== "in") return
    return api.subscribeEvents(
      { onState: setState, onTelemetry: setTelemetry, onModules: setModules },
      () => setAuth("out"),
    )
  }, [auth])

  // login resolves false on refused credentials; a RateLimitError propagates so
  // the form can show the wait.
  const login = useCallback(async (name: string, pass: string, remember: boolean) => {
    let who: string
    try {
      who = (await api.login(name, pass, remember)).user
    } catch (e) {
      if (e instanceof api.AuthError) return false
      throw e
    }
    const s = await api.getState()
    if (s) setState(s)
    setUser(who)
    setAuth("in")
    return true
  }, [])

  // The UI signs out even if the request fails: dropping auth closes the event
  // stream and returns to the login screen either way.
  // all signs out every session, on every device.
  const logout = useCallback(async (all = false) => {
    try {
      await api.logout(all)
    } catch {
      // server unreachable: its session expires on its own
    } finally {
      setState(null)
      setTelemetry(null)
      setModules(null)
      setUser(null)
      setAuth("out")
    }
  }, [])

  const refresh = useCallback(async () => {
    await api.refresh()
    const s = await api.getState()
    if (s) setState(s)
  }, [])

  return { state, telemetry, modules, auth, user, login, logout, refresh }
}
