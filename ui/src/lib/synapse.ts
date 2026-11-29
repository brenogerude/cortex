// Synapse field model for the login background: a jittered grid of points,
// each linked to its nearest neighbours, and signals that travel along the
// links a few hops and light the point they reach. Pure and deterministic for
// a seeded RNG; the canvas renderer owns time, pointer and drawing.

// links is the adjacency list (neighbours both ways) used for traversal;
// edges() derives the unique pairs used for drawing. ox/oy is the rest
// position, x/y the drawn one (the renderer adds a slow drift).
export type Node = { x: number; y: number; ox: number; oy: number; phase: number; links: number[]; glow: number }

export type Signal = { from: number; to: number; t: number; hops: number; speed: number }

export const MAX_NODES = 260
export const MAX_SIGNALS = 90
const LINKS_PER_NODE = 3
const FIRE_FANOUT = 3
const FIRE_HOPS = 3
const GLOW_DECAY = 2.4

// seeded is mulberry32: a small, fast PRNG returning [0, 1).
export function seeded(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

// buildField lays one point per cell (jitter 0.7 of a cell) and widens the
// cell until the count fits MAX_NODES. Each point links to its 3 nearest
// within 1.9 cells; a pair is linked once, in both adjacency lists.
export function buildField(w: number, h: number, rand: () => number, spacing = 64): Node[] {
  if (w <= 0 || h <= 0) return []
  let s = Math.max(1, spacing)
  while (Math.ceil(w / s) * Math.ceil(h / s) > MAX_NODES) s *= 1.08
  const cols = Math.ceil(w / s)
  const rows = Math.ceil(h / s)
  const nodes: Node[] = []
  for (let r = 0; r < rows; r++) {
    for (let c = 0; c < cols; c++) {
      const x = (c + 0.5 + (rand() - 0.5) * 0.7) * s
      const y = (r + 0.5 + (rand() - 0.5) * 0.7) * s
      nodes.push({ x, y, ox: x, oy: y, phase: rand() * Math.PI * 2, links: [], glow: 0 })
    }
  }
  const range = s * 1.9
  const range2 = range * range
  const near: { j: number; d: number }[] = []
  for (let i = 0; i < nodes.length; i++) {
    near.length = 0
    const a = nodes[i]
    for (let j = 0; j < nodes.length; j++) {
      if (j === i) continue
      const dx = nodes[j].ox - a.ox
      const dy = nodes[j].oy - a.oy
      const d = dx * dx + dy * dy
      if (d <= range2) near.push({ j, d })
    }
    near.sort((p, q) => p.d - q.d)
    for (let k = 0; k < Math.min(LINKS_PER_NODE, near.length); k++) {
      const j = near[k].j
      if (!a.links.includes(j)) {
        a.links.push(j)
        nodes[j].links.push(i)
      }
    }
  }
  return nodes
}

// edges lists every linked pair once, lower index first.
export function edges(nodes: Node[]): [number, number][] {
  const out: [number, number][] = []
  for (let i = 0; i < nodes.length; i++) {
    for (const j of nodes[i].links) if (j > i) out.push([i, j])
  }
  return out
}

// falloff is a gaussian (sigma = radius/2.2) shifted and rescaled so it is 1
// at 0 and reaches exactly 0 at radius, with no step at the edge.
export function falloff(d: number, radius: number): number {
  if (radius <= 0 || d >= radius) return 0
  const sigma = radius / 2.2
  const edge = Math.exp(-(radius * radius) / (2 * sigma * sigma))
  const g = Math.exp(-(d * d) / (2 * sigma * sigma))
  return (g - edge) / (1 - edge)
}

// nearest returns the index of the point closest to (x, y), -1 when empty.
export function nearest(nodes: Node[], x: number, y: number): number {
  let best = -1
  let bestD = Infinity
  for (let i = 0; i < nodes.length; i++) {
    const dx = nodes[i].x - x
    const dy = nodes[i].y - y
    const d = dx * dx + dy * dy
    if (d < bestD) {
      bestD = d
      best = i
    }
  }
  return best
}

const speedOf = (rand: () => number) => 1.6 + rand() * 0.8

// fire starts up to 3 signals from the point nearest `at`, one per link, and
// lights that point.
export function fire(nodes: Node[], at: { x: number; y: number }, rand: () => number): Signal[] {
  const from = nearest(nodes, at.x, at.y)
  if (from < 0) return []
  const n = nodes[from]
  n.glow = 1
  const pool = n.links.slice()
  const out: Signal[] = []
  while (pool.length > 0 && out.length < FIRE_FANOUT) {
    const to = pool.splice(Math.floor(rand() * pool.length), 1)[0]
    out.push({ from, to, t: 0, hops: FIRE_HOPS, speed: speedOf(rand) })
  }
  return out
}

// step advances every signal by dt seconds. Glow decays first, then each
// arrival lights its target and, with hops left, branches to 1-2 links of the
// target other than the one it came along. Arrived signals are dropped and the
// oldest are trimmed past MAX_SIGNALS. The array is compacted in place.
export function step(nodes: Node[], signals: Signal[], dt: number, rand: () => number): Signal[] {
  const k = Math.exp(-dt * GLOW_DECAY)
  for (const n of nodes) n.glow *= k
  const count = signals.length
  let w = 0
  for (let i = 0; i < count; i++) {
    const s = signals[i]
    s.t += s.speed * dt
    if (s.t < 1) {
      signals[w++] = s
      continue
    }
    const target = nodes[s.to]
    if (!target) continue
    target.glow = 1
    if (s.hops <= 1) continue
    const pool = target.links.filter((j) => j !== s.from)
    const branches = Math.min(pool.length, rand() < 0.5 ? 1 : 2)
    for (let b = 0; b < branches; b++) {
      const to = pool.splice(Math.floor(rand() * pool.length), 1)[0]
      signals.push({ from: s.to, to, t: 0, hops: s.hops - 1, speed: speedOf(rand) })
    }
  }
  // Branches were appended after `count`; slide them down behind the survivors.
  for (let i = count; i < signals.length; i++) signals[w++] = signals[i]
  signals.length = w
  if (signals.length > MAX_SIGNALS) signals.splice(0, signals.length - MAX_SIGNALS)
  return signals
}
