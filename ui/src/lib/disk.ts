// Pure presentation helpers for a backing Disk. Unit-testable, no side effects.
import type { Disk } from "./types"

// usbGeneration maps a negotiated USB link speed (Mbps) to its spec generation.
// Empty when the speed is unknown or below Hi-Speed.
export function usbGeneration(mbps: number): string {
  if (mbps >= 20000) return "3.2 gen2x2"
  if (mbps >= 10000) return "3.1 gen2"
  if (mbps >= 5000) return "3.0"
  if (mbps >= 480) return "2.0"
  return ""
}

// linkSpeed renders Mbps as "480 Mbps" or "5 Gbps"; empty when unknown.
export function linkSpeed(mbps: number): string {
  if (mbps <= 0) return ""
  if (mbps >= 1000) {
    const g = mbps / 1000
    return `${Number.isInteger(g) ? g : g.toFixed(1)} Gbps`
  }
  return `${mbps} Mbps`
}

// busLabel is the human transport string: "SATA", "NVMe", or a USB generation
// with its negotiated speed, e.g. "USB 2.0 (480 Mbps)".
export function busLabel(d: Disk): string {
  switch (d.bus) {
    case "nvme":
      return "NVMe"
    case "sata":
      return "SATA"
    case "scsi":
      return "SCSI"
    case "usb": {
      const gen = usbGeneration(d.linkMbps)
      const spd = linkSpeed(d.linkMbps)
      const head = gen ? `USB ${gen}` : "USB"
      return spd ? `${head} (${spd})` : head
    }
    default:
      return d.bus || "unknown"
  }
}

// mediaLabel distinguishes a spinning disk from solid-state.
export function mediaLabel(d: Disk): string {
  return d.rotational ? "HDD" : "SSD"
}
