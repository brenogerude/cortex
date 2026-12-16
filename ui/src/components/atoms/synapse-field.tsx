import { useEffect, useRef } from "react"

import { useReducedMotion } from "@/hooks/use-reduced-motion"
import { useDark } from "@/lib/theme"
import { buildField, edges, falloff, fire, type Node, seeded, type Signal, step } from "@/lib/synapse"

// Tuning. Alphas sit below the plan's ceiling: on the near-white canvas the
// brand blue reads loud quickly, and the field should stay a texture.
const RADIUS = 180
const BASE_ALPHA = 0.12
const NEAR_ALPHA = 0.55
const GLOW_ALPHA = 0.34
const LINK_ALPHA = 0.2
const SIGNAL_ALPHA = 0.7
const RING_ALPHA = 0.2
const DRIFT_PX = 3
const FIRE_EVERY_PX = 90
const AMBIENT_MIN_S = 2.8
const AMBIENT_SPAN_S = 1.7
const MAX_DT = 0.05
const TAIL = 0.18


function brandColor(): string {
  const v = getComputedStyle(document.documentElement).getPropertyValue("--brand").trim()
  return v || "#0190ff"
}

// SynapseField is the login background: a quiet field of brand-blue points
// that brighten near the pointer, link to their neighbours, and carry small
// pulses fired by pointer travel. Decorative only, so hidden from assistive
// tech and transparent to the pointer.
export function SynapseField() {
  const ref = useRef<HTMLCanvasElement>(null)
  const reduced = useReducedMotion()
  const dark = useDark() // the brand color is read when the field starts

  useEffect(() => {
    const canvas = ref.current
    const ctx = canvas?.getContext("2d")
    if (!canvas || !ctx) return
    const color = brandColor()
    const rand = seeded(0xc0e7e)
    let nodes: Node[] = []
    let pairs: [number, number][] = []
    let f = new Float32Array(0)
    let signals: Signal[] = []
    let w = 0
    let h = 0

    const resize = () => {
      const dpr = Math.min(2, window.devicePixelRatio || 1)
      w = canvas.clientWidth
      h = canvas.clientHeight
      canvas.width = Math.round(w * dpr)
      canvas.height = Math.round(h * dpr)
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      nodes = buildField(w, h, rand)
      pairs = edges(nodes)
      f = new Float32Array(nodes.length)
      signals = []
    }

    const drawStatic = () => {
      ctx.clearRect(0, 0, w, h)
      ctx.fillStyle = color
      ctx.globalAlpha = BASE_ALPHA
      ctx.beginPath()
      for (const n of nodes) {
        ctx.moveTo(n.x + 1.4, n.y)
        ctx.arc(n.x, n.y, 1.4, 0, Math.PI * 2)
      }
      ctx.fill()
      ctx.globalAlpha = 1
    }

    if (reduced) {
      // One still frame; the observer only redraws it at the new size.
      const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => { resize(); drawStatic() }) : null
      resize()
      drawStatic()
      ro?.observe(canvas)
      return () => ro?.disconnect()
    }

    // Pointer state: target from events, eased focus drawn from. Until the
    // first event a virtual focus drifts slowly around the card.
    let hasPointer = false
    let tx = 0
    let ty = 0
    let fx = -1
    let fy = -1
    let travel = 0
    let lastX = 0
    let lastY = 0
    let time = 0
    let nextAmbient = AMBIENT_MIN_S
    let prev = 0
    let raf = 0

    const onMove = (e: PointerEvent) => {
      const r = canvas.getBoundingClientRect()
      const x = e.clientX - r.left
      const y = e.clientY - r.top
      if (hasPointer) travel += Math.hypot(x - lastX, y - lastY)
      hasPointer = true
      lastX = x
      lastY = y
      tx = x
      ty = y
      if (travel >= FIRE_EVERY_PX) {
        travel = 0
        const s = fire(nodes, { x, y }, rand)
        for (const sig of s) signals.push(sig)
      }
    }

    const frame = (now: number) => {
      raf = 0
      const dt = prev ? Math.min(MAX_DT, (now - prev) / 1000) : 0
      prev = now
      time += dt

      if (!hasPointer) {
        tx = w / 2 + Math.sin(time * 0.13) * w * 0.22
        ty = h / 2 + Math.cos(time * 0.09) * h * 0.2
      }
      if (fx < 0) {
        fx = tx
        fy = ty
      }
      const k = 1 - Math.exp(-dt * 10)
      fx += (tx - fx) * k
      fy += (ty - fy) * k

      nextAmbient -= dt
      if (nextAmbient <= 0 && nodes.length > 0) {
        nextAmbient = AMBIENT_MIN_S + rand() * AMBIENT_SPAN_S
        const s = fire(nodes, nodes[Math.floor(rand() * nodes.length)], rand)
        for (const sig of s) signals.push(sig)
      }
      signals = step(nodes, signals, dt, rand)

      for (let i = 0; i < nodes.length; i++) {
        const n = nodes[i]
        n.x = n.ox + Math.sin(time * 0.35 + n.phase) * DRIFT_PX
        n.y = n.oy + Math.cos(time * 0.29 + n.phase * 1.3) * DRIFT_PX
        f[i] = falloff(Math.hypot(n.x - fx, n.y - fy), RADIUS)
      }

      ctx.clearRect(0, 0, w, h)
      ctx.strokeStyle = color
      ctx.fillStyle = color
      ctx.lineCap = "round"

      ctx.lineWidth = 0.6
      for (const [a, b] of pairs) {
        const m = Math.min(f[a], f[b])
        if (m <= 0.02) continue
        ctx.globalAlpha = LINK_ALPHA * m
        ctx.beginPath()
        ctx.moveTo(nodes[a].x, nodes[a].y)
        ctx.lineTo(nodes[b].x, nodes[b].y)
        ctx.stroke()
      }

      for (let i = 0; i < nodes.length; i++) {
        const n = nodes[i]
        const g = n.glow
        ctx.globalAlpha = Math.min(1, BASE_ALPHA + NEAR_ALPHA * f[i] + GLOW_ALPHA * g)
        ctx.beginPath()
        ctx.arc(n.x, n.y, 1.4 + 0.9 * f[i] + 1.2 * g, 0, Math.PI * 2)
        ctx.fill()
        if (g > 0.4) {
          ctx.globalAlpha = RING_ALPHA * g
          ctx.lineWidth = 0.8
          ctx.beginPath()
          ctx.arc(n.x, n.y, 4 + 10 * (1 - g), 0, Math.PI * 2)
          ctx.stroke()
        }
      }

      for (const s of signals) {
        const a = nodes[s.from]
        const b = nodes[s.to]
        if (!a || !b) continue
        const dx = b.x - a.x
        const dy = b.y - a.y
        // The carrying link, faint, so a pulse never travels on nothing.
        ctx.globalAlpha = LINK_ALPHA * 0.5
        ctx.lineWidth = 0.6
        ctx.beginPath()
        ctx.moveTo(a.x, a.y)
        ctx.lineTo(b.x, b.y)
        ctx.stroke()
        const t0 = Math.max(0, s.t - TAIL)
        const hx = a.x + dx * s.t
        const hy = a.y + dy * s.t
        ctx.globalAlpha = SIGNAL_ALPHA * 0.45
        ctx.lineWidth = 1.2
        ctx.beginPath()
        ctx.moveTo(a.x + dx * t0, a.y + dy * t0)
        ctx.lineTo(hx, hy)
        ctx.stroke()
        ctx.globalAlpha = SIGNAL_ALPHA
        ctx.beginPath()
        ctx.arc(hx, hy, 1, 0, Math.PI * 2)
        ctx.fill()
      }
      ctx.globalAlpha = 1

      if (!document.hidden) raf = requestAnimationFrame(frame)
    }

    const start = () => {
      if (raf || document.hidden) return
      prev = 0
      raf = requestAnimationFrame(frame)
    }
    const onVisibility = () => {
      if (document.hidden) {
        if (raf) cancelAnimationFrame(raf)
        raf = 0
      } else start()
    }

    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(resize) : null
    resize()
    ro?.observe(canvas)
    window.addEventListener("pointermove", onMove, { passive: true })
    document.addEventListener("visibilitychange", onVisibility)
    start()
    return () => {
      if (raf) cancelAnimationFrame(raf)
      ro?.disconnect()
      window.removeEventListener("pointermove", onMove)
      document.removeEventListener("visibilitychange", onVisibility)
    }
  }, [reduced, dark])

  return <canvas ref={ref} aria-hidden="true" className="pointer-events-none absolute inset-0 size-full" />
}
