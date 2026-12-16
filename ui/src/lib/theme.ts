// The theme: always light, always dark, or as the system is now. The choice
// belongs to this browser. "dark" on <html> is what index.css reads;
// public/theme.js sets it before the first paint, by the same rule.
import { useSyncExternalStore } from "react"

export type ThemeChoice = "light" | "dark" | "system"

const KEY = "cortex.theme"
const listeners = new Set<() => void>()
const system = typeof window !== "undefined" && window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null

const asChoice = (v: string | null): ThemeChoice => (v === "light" || v === "dark" ? v : "system")

function stored(): ThemeChoice {
  try {
    return asChoice(localStorage.getItem(KEY))
  } catch {
    return "system"
  }
}

let choice = stored()
const isDark = () => choice === "dark" || (choice === "system" && Boolean(system?.matches))

function apply() {
  const dark = isDark()
  document.documentElement.classList.toggle("dark", dark)
  // The bar of a phone's browser takes the color of the page's edge.
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", dark ? "#0e0f11" : "#f4f5f7")
  listeners.forEach((f) => f())
}

// installTheme applies the choice and follows the system and other tabs.
export function installTheme() {
  apply()
  system?.addEventListener("change", apply)
  window.addEventListener("storage", (e) => {
    if (e.key !== KEY || e.newValue === null) return // a sign-out elsewhere clears it and puts it back
    choice = asChoice(e.newValue)
    apply()
  })
}

export function setTheme(next: ThemeChoice) {
  choice = next
  storeTheme()
  apply()
}

// storeTheme writes the choice down. Signing out clears the storage, and the
// sign-in screen should not change color because of it.
export function storeTheme() {
  if (choice === "system" && stored() === "system") return
  try {
    localStorage.setItem(KEY, choice)
  } catch {
    // storage can be blocked: the choice lasts until the page is closed
  }
}

function subscribe(f: () => void) {
  listeners.add(f)
  return () => void listeners.delete(f)
}
export const useTheme = () => useSyncExternalStore(subscribe, () => choice)
// useDark is for what does not read the colors from index.css.
export const useDark = () => useSyncExternalStore(subscribe, isDark)
