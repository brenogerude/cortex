import type { TileHue } from "@/components/atoms/glyph-tile"
import {
  BackupIcon,
  ContainerIcon,
  CpuIcon,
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
  UpdateIcon, UsersIcon,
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
// exact order, under their group heading, and the command palette. No group
// shares its name with a page, so a name always means one thing.
// `to` is relative to /control-panel. `hue` picks the section's glyph tile
// color.
export const SECTIONS: Section[] = [
  { to: "system-health", label: "System Health", icon: DashboardSpeedIcon, hue: "purple", group: "System", keywords: ["CPU", "Memory", "RAM", "GPU", "Temperature", "Load", "Uptime", "Accelerator", "Monitoring"] },
  { to: "users", label: "Users and Groups", icon: UsersIcon, hue: "pink", group: "System", keywords: ["User", "Group", "Account", "Password", "sudo", "Admin", "root", "SSH", "SSH key", "authorized_keys", "Login", "Permissions"] },
  { to: "updates", label: "Updates", icon: UpdateIcon, hue: "blue", group: "System", keywords: ["Update", "Upgrade", "apt", "Package", "Security update", "Automatic", "unattended-upgrades", "Kernel", "Restart", "Reboot"] },
  { to: "kernel", label: "Kernel", icon: CpuIcon, hue: "orange", group: "System", keywords: ["Kernel", "Boot", "Flag", "cmdline", "GRUB", "Driver", "Module", "modprobe", "Parameter", "Restart", "Reboot"] },
  { to: "dependencies", label: "Dependencies", icon: PackageIcon, hue: "ink", group: "System", keywords: ["Package", "Module", "Install", "apt"] },
  { to: "disks", label: "Disks", icon: HardDriveIcon, hue: "ink", group: "Files", keywords: ["SMART", "Drive", "HDD", "SSD", "NVMe", "Partition", "Format", "Wipe"] },
  { to: "storage", label: "Storage Pools", icon: DatabaseIcon, hue: "blue", group: "Files", keywords: ["Btrfs", "Pool", "RAID", "Volume", "Filesystem", "Snapshot", "Capacity", "Storage"] },
  { to: "shared-folder", label: "Shared Folders", icon: FolderSharedIcon, hue: "green", group: "Files", keywords: ["Share", "Folder", "Permissions", "Access"] },
  { to: "file-services", label: "File Sharing", icon: ShareIcon, hue: "orange", group: "Files", keywords: ["SMB", "Samba", "CIFS", "SFTP", "FTP", "NFS", "WebDAV", "AFP", "Time Machine", "File sharing", "Windows share"] },
  { to: "backup", label: "Backup and Restore", icon: BackupIcon, hue: "green", group: "Files", keywords: ["rsync", "Restore", "Snapshot", "Sync", "Archive", "Copy"] },
  { to: "containers", label: "Containers", icon: ContainerIcon, hue: "blue", group: "Apps and Tasks", keywords: ["Docker", "Compose", "Stack", "Image", "Portainer", "App", "Port"] },
  { to: "services", label: "Background Services", icon: ServicesIcon, hue: "orange", group: "Apps and Tasks", keywords: ["systemd", "Service", "Unit", "Daemon", "SSH", "Start", "Stop", "Restart", "Process"] },
  { to: "scheduler", label: "Scheduled Tasks", icon: SchedulerIcon, hue: "purple", group: "Apps and Tasks", keywords: ["Scheduler", "Cron", "Crontab", "Timer", "Job", "Task", "Schedule"] },
  { to: "network", label: "Connections", icon: GlobalIcon, hue: "blue", group: "Network", keywords: ["LAN", "IP", "DHCP", "DNS", "Gateway", "Route", "Interface", "Ethernet", "Bridge", "VPN", "WireGuard", "Hostname"] },
  { to: "firewall", label: "Firewall", icon: LockIcon, hue: "pink", group: "Network", keywords: ["Port", "iptables", "nftables", "Rule", "NAT", "Forward", "Allow", "Block"] },
  { to: "security", label: "Security", icon: ShieldIcon, hue: "green", group: "Network", keywords: ["Certificate", "TLS", "SSL", "HTTPS", "Session", "Login", "Token"] },
  { to: "nodes", label: "Nodes", icon: ServerStackIcon, hue: "blue", group: "Cluster", keywords: ["Node", "Master", "Worker", "Cluster", "Join", "Pair"] },
  { to: "topology", label: "Topology", icon: NetworkIcon, hue: "purple", group: "Cluster", keywords: ["Map", "Link", "Latency", "Graph", "Cluster"] },
]
