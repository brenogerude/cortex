import { createContext, useContext, useEffect, useRef } from "react"

import type { ModulesData } from "@/lib/types"

// ModulesContext carries every module's state version, pushed by the "modules"
// SSE event. useCortex is the only writer.
export const ModulesContext = createContext<ModulesData | null>(null)

// moduleVersion is a module's version, or undefined before the first event.
export function moduleVersion(m: ModulesData | null, name: string): number | undefined {
  return m?.modules.find((x) => x.name === name)?.version
}

// useModuleChange calls onChange when the named module's stored state changes
// (its version grows) after the page has loaded, so the page refetches only
// its own data instead of polling or reloading everything. The first version
// seen is the baseline: the page loads on mount by itself.
export function useModuleChange(name: string, onChange: () => void): void {
  const version = moduleVersion(useContext(ModulesContext), name)
  const seen = useRef<number | undefined>(undefined)
  const cb = useRef(onChange)
  useEffect(() => {
    cb.current = onChange
  })
  useEffect(() => {
    if (version === undefined) return
    const prev = seen.current
    seen.current = version
    if (prev !== undefined && version !== prev) cb.current()
  }, [version])
}
