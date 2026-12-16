import { act, fireEvent, render, screen } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import css from "@/index.css?raw"
import script from "../../public/theme.js?raw"

// start loads the theme anew, as a page does, with what the browser kept and
// what the system is set to.
async function start(kept: string | null, systemDark: boolean) {
  vi.resetModules()
  document.documentElement.className = ""
  const store = new Map<string, string>(kept ? [["cortex.theme", kept]] : [])
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v), clear: () => store.clear(),
  })
  const media = { matches: systemDark, f: () => {}, addEventListener: (_: string, f: () => void) => void (media.f = f) }
  vi.stubGlobal("matchMedia", () => media)
  const theme = await import("@/lib/theme")
  const { ThemeMenu } = await import("@/components/molecules/theme-menu")
  return { store, media, theme, ThemeMenu }
}
const dark = () => document.documentElement.classList.contains("dark")

describe("theme", () => {
  beforeEach(() => vi.unstubAllGlobals())

  const testCases = [
    { given: "nothing chosen, a light system", kept: null, system: false, want: false },
    { given: "nothing chosen, a dark system", kept: null, system: true, want: true },
    { given: "always light, a dark system", kept: "light", system: true, want: false },
    { given: "always dark, a light system", kept: "dark", system: false, want: true },
    { given: "the system chosen, a dark system", kept: "system", system: true, want: true },
    { given: "an unknown value, a light system", kept: "blue", system: false, want: false },
  ]
  it.each(testCases)("GIVEN $given: WHEN the page opens -> THEN the first paint and the app agree", async ({ kept, system, want }) => {
    const { theme } = await start(kept, system)
    new Function(script)()
    expect(dark()).toBe(want)
    theme.installTheme()
    expect(dark()).toBe(want)
  })

  it("GIVEN the system chosen: WHEN the system changes -> THEN the page does; with a fixed choice it does not", async () => {
    const { theme, media } = await start(null, false)
    theme.installTheme()
    media.matches = true
    media.f()
    expect(dark()).toBe(true)
    theme.setTheme("light")
    media.f()
    expect(dark()).toBe(false)
  })

  it("GIVEN another tab: WHEN it chooses dark, then signs out -> THEN this one is dark and stays so", async () => {
    const { theme } = await start("light", false)
    theme.installTheme()
    window.dispatchEvent(new StorageEvent("storage", { key: "cortex.theme", newValue: "dark" }))
    expect(dark()).toBe(true)
    window.dispatchEvent(new StorageEvent("storage", { key: null }))
    expect(dark()).toBe(true)
  })

  it("GIVEN the menu: WHEN Dark, then System is picked -> THEN it applies, is kept, and outlives a sign-out", async () => {
    const { theme, store, ThemeMenu } = await start(null, false)
    theme.installTheme()
    render(<ThemeMenu />)
    fireEvent.click(screen.getByRole("button", { name: "Theme: System" }))
    await act(async () => void fireEvent.click(await screen.findByRole("radio", { name: "Dark" })))
    expect(dark()).toBe(true)
    store.clear()
    theme.storeTheme()
    expect(store.get("cortex.theme")).toBe("dark")
    fireEvent.click(screen.getByRole("button", { name: "Theme: Dark" }))
    await act(async () => void fireEvent.click(await screen.findByRole("radio", { name: "System" })))
    expect(dark()).toBe(false)
    expect(store.get("cortex.theme")).toBe("system")
  })
})

// Text must be readable on every surface it sits on, in both themes.
describe("contrast", () => {
  const block = (start: string) => {
    const from = css.indexOf(`\n${start} {`)
    return Object.fromEntries([...css.slice(from, css.indexOf("\n}", from)).matchAll(/--([\w-]+): (#[0-9a-f]{6,8});/g)].map((m) => [m[1], m[2]]))
  }
  const light = block(":root")
  const themes = { light, dark: { ...light, ...block(".dark") } }
  const rgb = (hex: string, on = "#000000"): number[] => {
    const a = hex.length > 7 ? parseInt(hex.slice(7), 16) / 255 : 1
    const n = (h: string, i: number) => parseInt(h.slice(1 + i * 2, 3 + i * 2), 16)
    return [0, 1, 2].map((i) => n(hex, i) * a + n(on, i) * (1 - a))
  }
  const lum = (c: number[]) => c.map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0)
  const ratio = (fg: string, bg: string) => {
    const [a, b] = [lum(rgb(fg, bg)), lum(rgb(bg))].sort((x, y) => y - x)
    return (a + 0.05) / (b + 0.05)
  }
  const testCases = [
    ...(["light", "dark"] as const).flatMap((theme) => ["background", "card", "panel-2", "popover", "muted"].flatMap((bg) => ["foreground", "muted-foreground"].map((fg) => ({ theme, fg, bg, least: 4.5 })))),
    ...["danger", "warning", "success", "brand", "violet", "attention"].flatMap((fg) => ["card", "panel-2", "popover"].map((bg) => ({ theme: "dark" as const, fg, bg, least: 4.5 }))),
    { theme: "dark" as const, fg: "destructive-foreground", bg: "destructive", least: 4.5 },
    { theme: "dark" as const, fg: "primary-foreground", bg: "primary", least: 4.5 },
  ]
  it.each(testCases)("GIVEN the $theme theme: WHEN $fg is on $bg -> THEN it is readable", ({ theme, fg, bg, least }) => {
    expect(ratio(themes[theme][fg], themes[theme][bg])).toBeGreaterThanOrEqual(least)
  })
})
