import type { DiskEntry } from "@/lib/types"

// The machine has one bay (an enclosure) with numbered slots; a disk's bayNo
// is its slot in that bay. slotText is how a slot is named on screen.
export function slotText(no: number): string {
  return `Bay - Slot ${no}`
}

// deviceKey orders kernel names the way the kernel assigns them: sda..sdz
// before sdaa (shorter first), and numbers inside names compared as numbers
// (nvme0n1 before nvme10n1).
function compareDevice(a: string, b: string): number {
  const x = a.replace(/^\/dev\//, "")
  const y = b.replace(/^\/dev\//, "")
  const sd = /^sd[a-z]+$/
  if (sd.test(x) && sd.test(y) && x.length !== y.length) return x.length - y.length
  return x.localeCompare(y, "en", { numeric: true })
}

// orderDisks puts the disks in the order you find them on the hardware:
// first the ones in no bay, by device (sda, sdb, ...); then the ones in the
// bay, by slot. A disk with no device (detached) sorts after those with one.
export function orderDisks(disks: DiskEntry[]): DiskEntry[] {
  return [...disks].sort((a, b) => {
    const ab = a.bayNo > 0
    const bb = b.bayNo > 0
    if (ab !== bb) return ab ? 1 : -1
    if (ab) return a.bayNo - b.bayNo
    if (!a.device || !b.device) return a.device ? -1 : b.device ? 1 : a.alias.localeCompare(b.alias)
    return compareDevice(a.device, b.device)
  })
}
