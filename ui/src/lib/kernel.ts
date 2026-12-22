import type { ChipTone } from "@/components/atoms/chip"
import type { KernelData, KernelParam } from "@/lib/types"

export const OPTION_STATE: Record<string, { chip: string; tone: ChipTone; text: string }> = {
  active: { chip: "Active", tone: "ok", text: "The driver uses it now." },
  restart: { chip: "After restart", tone: "warn", text: "The driver takes it when the machine restarts." },
  unloaded: { chip: "Driver not in use", tone: "neutral", text: "It applies as soon as the driver loads, for example when its card is installed." },
  hidden: { chip: "Set", tone: "neutral", text: "This driver does not show the value it uses." },
  differs: { chip: "Not taken", tone: "bad", text: "The driver started with another value: it may not accept this one." },
}

export const FLAG_STATE: Record<string, { chip: string; tone: ChipTone }> = {
  active: { chip: "Active", tone: "ok" },
  restart: { chip: "After restart", tone: "warn" },
  trial: { chip: "Waiting for its trial", tone: "warn" },
  trying: { chip: "On trial", tone: "brand" },
  failed: { chip: "Not in force", tone: "bad" },
  leaving: { chip: "Being taken out", tone: "warn" },
}

// TRIAL_TEXT says where a change of flags stands, and what to do about it.
export const TRIAL_TEXT: Record<string, { title: string; text: string; tone: string }> = {
  waiting: { title: "The change of flags waits for its trial start", tone: "bg-warning/10",
    text: "Restart the machine to try it, for that start only. If the machine does not come back, turn its power off and on: it starts with the flags it has now. Once it is back, keep the change on this page." },
  running: { title: "The machine came up with the change. Keep it?", tone: "bg-brand/10",
    text: "Check that everything works first. Until you keep it, the next restart goes back to the flags before." },
  failed: { title: "The trial start did not come up", tone: "bg-danger/10",
    text: "The machine is running with the flags it had before. Nothing to undo." },
  expired: { title: "The change was tried, but not kept", tone: "bg-warning/10",
    text: "The machine restarted before anyone kept it, so it went back to the flags before. To try again, dismiss this and make the change again." },
}

// restartText is what the person accepts by restarting this machine.
export function restartText(d: KernelData): string {
  const parts = ["Everything on it stops and comes back, containers and shared folders included."]
  if (d.router) parts.push("Your network goes through this machine: the internet stops for the whole house meanwhile.")
  if (d.trial?.state === "waiting") parts.push("This is the trial start of the new flags. If the machine does not come back, turn its power off and on.")
  if (d.trial?.state === "running") parts.push("The flags on trial were not kept: it starts without them.")
  return parts.join(" ")
}

export const isSwitch = (p?: KernelParam) => p?.type === "bool" || p?.type === "invbool"

// paramHint says what kind of value an option takes.
export function paramHint(p: KernelParam): string {
  const list = p.type.startsWith("array of ")
  const kind = p.type.replace("array of ", "")
  const one = kind === "" || kind === "charp" || kind === "string" ? "text" : "a number"
  return `${list ? `A list separated by commas, each ${one}.` : one === "text" ? "Text, without spaces." : "A number."}${p.live ? ` Now: ${p.live}.` : ""}`
}
