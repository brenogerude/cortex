import { type RefObject, useCallback, useEffect, useRef, useState } from "react"

export const MIN_ZOOM = 0.15
export const MAX_ZOOM = 3

export type View = { s: number; x: number; y: number }

// zoomView zooms a view by f around the viewport point (px, py), so the
// point under the cursor (or between the fingers) stays put.
export function zoomView(v: View, f: number, px: number, py: number): View {
  const s = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, v.s * f))
  const k = s / v.s
  return { s, x: px - (px - v.x) * k, y: py - (py - v.y) * k }
}

// scroller is the nearest ancestor that scrolls the page, or the document.
function scroller(el: HTMLElement): HTMLElement {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const y = getComputedStyle(p).overflowY
    if ((y === "auto" || y === "scroll") && p.clientHeight > 0) return p
  }
  return (document.scrollingElement as HTMLElement | null) ?? document.documentElement
}

// roomFor is the tallest the viewport may be with the page around it (what
// sits above and below it) still on screen, so the page itself never needs a
// scroll and the stage is explored by zooming instead.
function roomFor(el: HTMLElement): number {
  const box = scroller(el)
  const page = box === document.scrollingElement || box === document.documentElement
  const top = page ? 0 : box.getBoundingClientRect().top
  const r = el.getBoundingClientRect()
  const above = r.top - top + box.scrollTop
  // Content bottom from the children, not scrollHeight: scrollHeight is never
  // under clientHeight, so a short page would read its empty tail as content.
  let end = r.bottom
  for (const k of Array.from(box.children)) end = Math.max(end, k.getBoundingClientRect().bottom)
  const below = end - r.bottom + parseFloat(getComputedStyle(box).paddingBottom || "0")
  const visible = page ? window.innerHeight : Math.min(box.clientHeight, window.innerHeight)
  return Math.max(320, Math.floor(visible - above - below))
}

// usePanZoom pans and zooms a stage inside a fixed viewport: wheel or
// trackpad pinch zooms around the pointer, one finger or the mouse drags,
// two fingers pinch, double-click zooms in, and + - 0 work from the
// keyboard. fit() sizes the viewport to the room the page leaves on screen
// and puts the whole stage in view; when the stage is shorter the viewport
// shrinks to it so no empty band is left under it.
export function usePanZoom(vp: RefObject<HTMLDivElement | null>, stage: RefObject<HTMLDivElement | null>) {
  const [view, setView] = useState<View>({ s: 1, x: 0, y: 0 })
  const [height, setHeight] = useState<number | null>(null)
  const ref = useRef(view)
  ref.current = view

  const zoomAt = useCallback((f: number, px?: number, py?: number) => {
    const el = vp.current
    if (!el) return
    setView((v) => zoomView(v, f, px ?? el.clientWidth / 2, py ?? el.clientHeight / 2))
  }, [vp])

  const fit = useCallback(() => {
    const el = vp.current, st = stage.current
    if (!el || !st) return
    const W = el.clientWidth, w = st.offsetWidth, h = st.offsetHeight
    const full = roomFor(el)
    if (!W || !w || !h) return
    const s = Math.min(W / w, full / h, 1)
    const H = Math.max(320, Math.min(full, Math.ceil(h * s)))
    setHeight(H)
    setView({ s, x: (W - w * s) / 2, y: Math.max(0, (H - h * s) / 2) })
  }, [vp, stage])

  useEffect(() => {
    const el = vp.current
    if (!el) return
    const wheel = (e: WheelEvent) => {
      e.preventDefault()
      const r = el.getBoundingClientRect()
      // A trackpad pinch arrives as a wheel with ctrlKey and small deltas.
      setView((v) => zoomView(v, Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.clientX - r.left, e.clientY - r.top))
    }
    const ptrs = new Map<number, { x: number; y: number }>()
    let last: { x: number; y: number; d: number; n: number } | null = null
    const gesture = () => {
      const p = [...ptrs.values()], r = el.getBoundingClientRect()
      return {
        x: p.reduce((s, q) => s + q.x, 0) / p.length - r.left,
        y: p.reduce((s, q) => s + q.y, 0) / p.length - r.top,
        d: p.length > 1 ? Math.hypot(p[0].x - p[1].x, p[0].y - p[1].y) : 0,
        n: p.length,
      }
    }
    const ignore = (e: Event) => (e.target as HTMLElement | null)?.closest?.("[data-zoombar]")
    const down = (e: PointerEvent) => {
      if (ignore(e)) return
      el.setPointerCapture?.(e.pointerId)
      ptrs.set(e.pointerId, { x: e.clientX, y: e.clientY })
      last = gesture()
      el.dataset.drag = "1"
    }
    const move = (e: PointerEvent) => {
      if (!ptrs.has(e.pointerId)) return
      ptrs.set(e.pointerId, { x: e.clientX, y: e.clientY })
      const g = gesture(), l = last
      if (l && g.n === l.n) {
        setView((v) => {
          const panned = { ...v, x: v.x + g.x - l.x, y: v.y + g.y - l.y }
          return g.n > 1 && l.d ? zoomView(panned, g.d / l.d, g.x, g.y) : panned
        })
      }
      last = g
    }
    const up = (e: PointerEvent) => {
      ptrs.delete(e.pointerId)
      last = ptrs.size ? gesture() : null
      if (!ptrs.size) delete el.dataset.drag
    }
    const dbl = (e: MouseEvent) => {
      if (ignore(e)) return
      const r = el.getBoundingClientRect()
      setView((v) => zoomView(v, 1.6, e.clientX - r.left, e.clientY - r.top))
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === "+" || e.key === "=") zoomAt(1.25)
      else if (e.key === "-") zoomAt(0.8)
      else if (e.key === "0") fit()
    }
    el.addEventListener("wheel", wheel, { passive: false })
    el.addEventListener("pointerdown", down)
    el.addEventListener("pointermove", move)
    el.addEventListener("pointerup", up)
    el.addEventListener("pointercancel", up)
    el.addEventListener("dblclick", dbl)
    el.addEventListener("keydown", key)
    return () => {
      el.removeEventListener("wheel", wheel)
      el.removeEventListener("pointerdown", down)
      el.removeEventListener("pointermove", move)
      el.removeEventListener("pointerup", up)
      el.removeEventListener("pointercancel", up)
      el.removeEventListener("dblclick", dbl)
      el.removeEventListener("keydown", key)
    }
  }, [vp, zoomAt, fit])

  return { view, viewRef: ref, height, zoomAt, fit }
}
