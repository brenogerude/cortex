import type { TileHue } from "@/components/atoms/glyph-tile"
import {
  BackupIcon,
  ContainerIcon,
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
  // keywords are what a person may type looking for this page: the
  // protocols, tools and terms it manages. The command palette matches them.
  keywords: string[]
}

// SECTIONS are the Control Panel sections: they drive its sidebar, in this
// exact order, under their group heading, and the command palette.
// `to` is relative to /control-panel. `hue` picks the section's glyph tile
// color.
export const SECTIONS: Section[] = [
  { to: "system-health", label: "System Health", icon: DashboardSpeedIcon, hue: "purple", group: "System", keywords: ["CPU", "Memory", "RAM", "GPU", "Temperature", "Load", "Uptime", "Accelerator", "Monitoring"] },
  { to: "disks", label: "Disks", icon: HardDriveIcon, hue: "ink", group: "Storage", keywords: ["SMART", "Drive", "HDD", "SSD", "NVMe", "Partition", "Format", "Wipe"] },
  { to: "storage", label: "Storage", icon: DatabaseIcon, hue: "blue", group: "Storage", keywords: ["Btrfs", "Pool", "RAID", "Volume", "Filesystem", "Snapshot", "Capacity"] },
  { to: "shared-folder", label: "Shared Folders", icon: FolderSharedIcon, hue: "green", group: "Storage", keywords: ["Share", "Folder", "Permissions", "Access"] },
  { to: "file-services", label: "File Services", icon: ShareIcon, hue: "orange", group: "Storage", keywords: ["SMB", "Samba", "CIFS", "SFTP", "FTP", "NFS", "WebDAV", "AFP", "Time Machine", "File sharing", "Windows share"] },
  { to: "containers", label: "Containers", icon: ContainerIcon, hue: "blue", group: "Services", keywords: ["Docker", "Compose", "Stack", "Image", "Portainer", "App", "Port"] },
  { to: "services", label: "Services", icon: ServicesIcon, hue: "orange", group: "Services", keywords: ["systemd", "Unit", "Daemon", "SSH", "Start", "Stop", "Restart", "Process"] },
  { to: "scheduler", label: "Scheduler", icon: SchedulerIcon, hue: "purple", group: "Services", keywords: ["Cron", "Crontab", "Timer", "Job", "Task", "Schedule"] },
  { to: "backup", label: "Backup and Restore", icon: BackupIcon, hue: "green", group: "Services", keywords: ["rsync", "Restore", "Snapshot", "Sync", "Archive", "Copy"] },
  { to: "network", label: "Network", icon: GlobalIcon, hue: "blue", group: "Network", keywords: ["IP", "DHCP", "DNS", "Gateway", "Route", "Interface", "Ethernet", "Bridge", "VPN", "WireGuard", "Hostname"] },
  { to: "firewall", label: "Firewall", icon: LockIcon, hue: "pink", group: "Network", keywords: ["Port", "iptables", "nftables", "Rule", "NAT", "Forward", "Allow", "Block"] },
  { to: "dependencies", label: "Dependencies", icon: PackageIcon, hue: "ink", group: "Cluster", keywords: ["Package", "Module", "Install", "Update", "Upgrade"] },
  { to: "topology", label: "Topology", icon: NetworkIcon, hue: "purple", group: "Cluster", keywords: ["Map", "Link", "Latency", "Graph", "Cluster"] },
  { to: "nodes", label: "Nodes", icon: ServerStackIcon, hue: "blue", group: "Cluster", keywords: ["Node", "Master", "Worker", "Cluster", "Join", "Pair"] },
  { to: "security", label: "Security", icon: ShieldIcon, hue: "green", group: "Cluster", keywords: ["Certificate", "TLS", "SSL", "HTTPS", "Password", "User", "Login", "Token"] },
]
