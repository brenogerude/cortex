// icons.tsx - the app's glyph names over lucide-react. Feature components
// import icons from here; only the shadcn primitives in components/ui name
// lucide-react directly.
import {
  ArrowRightLeft,
  Archive,
  Container,
  Layers,
  ArrowLeftRight,
  Maximize2,
  BadgeCheck,
  Monitor,
  Moon,
  Sun,
  Smartphone,
  ListFilter,
  X,
  Info,
  Unlink,
  Pause,
  FolderUp,
  History,
  Activity,
  Power,
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Brain,
  CalendarClock,
  Camera,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Copy,
  Check,
  Upload,
  SquareTerminal,
  CircleX,
  CircuitBoard,
  Clock,
  Crown,
  Link2,
  Cpu,
  Database,
  EllipsisVertical,
  Menu,
  File,
  Folder,
  FolderSymlink,
  Gauge,
  Globe,
  Gpu,
  HeartPulse,
  Download,
  HardDrive,
  LayoutGrid,
  LoaderCircle,
  Lock,
  User,
  Users,
  KeyRound,
  Eye,
  EyeOff,
  LogOut,
  Network,
  Package,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Server,
  ServerCog,
  Settings,
  Share2,
  Search,
  PanelLeftClose,
  PanelLeftOpen,
  Shield,
  Square,
  SquarePen,
  Thermometer,
  FileText,
  Timer,
  Trash2,
  TriangleAlert,
  type LucideIcon,
} from "lucide-react"

// IconGlyph is one icon shape: pass it to <Icon icon={...}/> or hold it in a
// prop to render later.
export type IconGlyph = LucideIcon

// Icon renders a single glyph. size and strokeWidth are pixel and stroke units;
// stroke defaults to 2, the identity's icon weight.
export function Icon({
  icon: Glyph,
  size,
  strokeWidth = 2,
  className,
}: {
  icon: IconGlyph
  size?: number
  strokeWidth?: number
  className?: string
}) {
  return <Glyph size={size} strokeWidth={strokeWidth} className={className} />
}

export const ActivityIcon = Activity
export const AlertIcon = TriangleAlert
export const AppsIcon = LayoutGrid
export const NetworkIcon = Network
export const PackageIcon = Package
export const ChevronDownIcon = ChevronDown
export const ChevronLeftIcon = ChevronLeft
export const ChevronRightIcon = ChevronRight
export const AlertCircleIcon = CircleAlert
export const ArrowDownIcon = ArrowDown
export const ArrowLeftIcon = ArrowLeft
export const ArrowUpIcon = ArrowUp
export const CancelCircleIcon = CircleX
export const CopyIcon = Copy
export const CheckIcon = Check
export const ContainerIcon = Container
export const ServerMoveIcon = ArrowRightLeft
export const StackIcon = Layers
export const ChipIcon = CircuitBoard
export const ClockIcon = Clock
export const MasterIcon = Crown
export const LinkedNodeIcon = Link2
export const HeartbeatIcon = HeartPulse
export const UpdateIcon = Download
export const DownloadIcon = Download
export const UploadIcon = Upload
export const TerminalIcon = SquareTerminal
export const SymlinkIcon = Link2
export const CpuIcon = Cpu
export const DashboardSpeedIcon = Gauge
export const DatabaseIcon = Database
export const DeleteIcon = Trash2
export const FileIcon = File
export const FolderIcon = Folder
export const FolderSharedIcon = FolderSymlink
export const GlobalIcon = Globe
export const HardDriveIcon = HardDrive
export const LoadingIcon = LoaderCircle
export const LogoutIcon = LogOut
export const MoreVerticalIcon = EllipsisVertical
export const MenuIcon = Menu
export const EditIcon = SquarePen
export const UnlinkIcon = Unlink
export const InfoIcon = Info
export const PlusIcon = Plus
export const PowerIcon = Power
export const RefreshIcon = RefreshCw
export const ServerStackIcon = Server
export const SettingsIcon = Settings
export const ShareIcon = Share2
export const ShieldIcon = Shield
export const SearchIcon = Search
export const SidebarCloseIcon = PanelLeftClose
export const SidebarOpenIcon = PanelLeftOpen
export const LockIcon = Lock
export const UserIcon = User
export const CertificateIcon = BadgeCheck
export const MonitorIcon = Monitor
export const MoonIcon = Moon
export const SunIcon = Sun
export const PhoneIcon = Smartphone
export const EyeIcon = Eye
export const EyeOffIcon = EyeOff
export const ThermometerIcon = Thermometer
export const TimerIcon = Timer
export const GpuIcon = Gpu
export const NpuIcon = Brain
export const ServicesIcon = ServerCog
export const SchedulerIcon = CalendarClock
export const CameraIcon = Camera
export const ReplaceIcon = ArrowLeftRight
export const GrowIcon = Maximize2
export const BackupIcon = Archive
export const RestoreIcon = History
export const FolderUpIcon = FolderUp
export const PacingIcon = Gauge
export const PauseIcon = Pause
export const PlayIcon = Play
export const StopIcon = Square
export const RestartIcon = RotateCcw
export const FileTextIcon = FileText
export const FilterIcon = ListFilter
export const CloseIcon = X
export const UsersIcon = Users
export const KeyIcon = KeyRound
