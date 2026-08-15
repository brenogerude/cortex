import { Button } from "@/components/ui/button"
import { TableCell, TableRow } from "@/components/ui/table"
import { formatBytes } from "@/lib/format"
import { Icon, CancelCircleIcon } from "@/lib/icons"
import type { ProcInfo } from "@/lib/types"

// ProcessRow renders one process with its stop action. Kernel threads cannot
// be signalled, so their action is disabled.
export function ProcessRow({ proc, onKill }: { proc: ProcInfo; onKill: (p: ProcInfo) => void }) {
  return (
    <TableRow data-testid="process-row">
      <TableCell className="num text-muted-foreground">{proc.pid}</TableCell>
      <TableCell className="font-medium text-foreground">
        {proc.name}
        {proc.kernel && <span className="ml-2 text-xs font-normal text-muted-foreground">Kernel</span>}
      </TableCell>
      <TableCell className="text-right num">{proc.cpuPct.toFixed(1)}%</TableCell>
      <TableCell className="text-right num">{proc.memPct.toFixed(1)}%</TableCell>
      <TableCell className="hidden text-right num text-muted-foreground sm:table-cell">{formatBytes(proc.rssBytes)}</TableCell>
      <TableCell className="w-10 text-right">
        <Button
          variant="ghost"
          size="icon-sm"
          className="text-danger"
          aria-label={`Stop ${proc.name} (${proc.pid})`}
          title={proc.kernel ? "Kernel threads cannot be stopped" : `Stop ${proc.name}`}
          disabled={proc.kernel}
          onClick={() => onKill(proc)}
        >
          <Icon icon={CancelCircleIcon} size={15} />
        </Button>
      </TableCell>
    </TableRow>
  )
}
