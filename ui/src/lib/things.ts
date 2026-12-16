// things.ts - images, volumes and networks as rows of one kind: a name, who
// uses it, and whether it can go.
import { formatBytes, relativeTime } from "./format"
import type { ContainerImage, ContainerNetworkInfo, ContainerVolume } from "./types"

export type ThingKind = "images" | "volumes" | "networks"

export interface Thing {
  id: string
  name: string
  /** What tells it apart from others of its kind. */
  line: string
  stack?: string
  usedBy: string[]
  /** Bytes; undefined while not measured. */
  size?: number
  /** Docker's own: it cannot go. */
  builtin?: boolean
}

export const ONE: Record<ThingKind, string> = { images: "image", volumes: "volume", networks: "network" }

export function imageThings(list: ContainerImage[]): Thing[] {
  return list.map((i) => ({
    id: i.id, name: i.tags[0] ?? "No name", usedBy: i.usedBy, size: i.size,
    line: [i.tags.some((t) => t.startsWith("cortex-before:")) ? "from before an update, to go back to" : "", i.tags.length > 1 ? `also ${i.tags.slice(1).join(", ")}` : "", i.tags.length === 0 ? `${i.id.slice(7, 19)}, a newer one took its name` : "", `made ${relativeTime(i.created)}`].filter(Boolean).join(", "),
  }))
}

export function volumeThings(list: ContainerVolume[], sizes: Record<string, number>): Thing[] {
  return list.map((v) => ({
    id: v.name, name: v.anonymous ? v.name.slice(0, 12) : v.name, stack: v.stack, usedBy: v.usedBy, size: sizes[v.name],
    line: v.anonymous ? "Made by Docker for an image, without a name" : v.driver === "local" ? "On this machine" : v.driver,
  }))
}

export function networkThings(list: ContainerNetworkInfo[]): Thing[] {
  return list.map((n) => ({
    id: n.id, name: n.name, stack: n.stack, usedBy: n.usedBy, builtin: n.builtin,
    line: [n.driver, ...(n.subnets ?? []), n.internal ? "no way out" : "", n.builtin ? "Docker's own" : ""].filter(Boolean).join(", "),
  }))
}

export const unused = (t: Thing) => t.usedBy.length === 0 && !t.builtin

export const usedLine = (t: Thing) =>
  t.usedBy.length === 0 ? "" : `Used by ${t.usedBy.slice(0, 3).join(", ")}${t.usedBy.length > 3 ? ` and ${t.usedBy.length - 3} more` : ""}`

// totalSize adds up what is measured: "1.2 GB", or "" when nothing is.
export function totalSize(list: Thing[]): string {
  const known = list.filter((t) => t.size !== undefined)
  return known.length === 0 ? "" : formatBytes(known.reduce((n, t) => n + (t.size ?? 0), 0))
}

export function filterThings(list: Thing[], query: string, onlyUnused: boolean): Thing[] {
  const q = query.trim().toLowerCase()
  return list.filter((t) => (!onlyUnused || unused(t)) && [t.name, t.line, t.stack ?? "", ...t.usedBy].some((v) => v.toLowerCase().includes(q)))
}
