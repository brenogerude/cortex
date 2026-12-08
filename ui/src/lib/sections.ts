import type { TileHue } from "@/components/atoms/glyph-tile"
import {
  BackupIcon,
  DashboardSpeedIcon,
  DatabaseIcon,
  FolderSharedIcon,
  GlobalIcon,
  HardDriveIcon,
  LockIcon,
  NetworkIcon,
  PackageIcon,
  SchedulerIcon,
  ServerStackIcon,
  ServicesIcon,
  ShareIcon,
  ShieldIcon,
  type IconGlyph,
} from "@/lib/icons"

export interface Section {
  to: string
  label: string
  icon: IconGlyph
  hue: TileHue
  group: string
}

// SECTIONS are the Control Panel sections: they drive its sidebar, in this
// exact order, under their group heading, and the command palette.
// `to` is relative to /control-panel. `hue` picks the section's glyph tile
// color.
export const SECTIONS: Section[] = [
  { to: "system-health", label: "System Health", icon: DashboardSpeedIcon, hue: "purple", group: "System" },
  { to: "disks", label: "Disks", icon: HardDriveIcon, hue: "ink", group: "Storage" },
  { to: "storage", label: "Storage", icon: DatabaseIcon, hue: "blue", group: "Storage" },
  { to: "shared-folder", label: "Shared Folders", icon: FolderSharedIcon, hue: "green", group: "Storage" },
  { to: "file-services", label: "File Services", icon: ShareIcon, hue: "orange", group: "Storage" },
  { to: "services", label: "Services", icon: ServicesIcon, hue: "orange", group: "Services" },
  { to: "scheduler", label: "Scheduler", icon: SchedulerIcon, hue: "purple", group: "Services" },
  { to: "backup", label: "Backup and Restore", icon: BackupIcon, hue: "green", group: "Services" },
  { to: "network", label: "Network", icon: GlobalIcon, hue: "blue", group: "Network" },
  { to: "firewall", label: "Firewall", icon: LockIcon, hue: "pink", group: "Network" },
  { to: "dependencies", label: "Dependencies", icon: PackageIcon, hue: "ink", group: "Cluster" },
  { to: "topology", label: "Topology", icon: NetworkIcon, hue: "purple", group: "Cluster" },
  { to: "nodes", label: "Nodes", icon: ServerStackIcon, hue: "blue", group: "Cluster" },
  { to: "security", label: "Security", icon: ShieldIcon, hue: "green", group: "Cluster" },
]
