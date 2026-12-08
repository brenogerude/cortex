import { Icon, ThermometerIcon, type IconGlyph } from "@/lib/icons"
import { Panel } from "@/components/atoms/panel"
import { AreaGraph } from "@/components/atoms/area-graph"
import { BarGraph } from "@/components/atoms/bar-graph"
import { MeterBar } from "@/components/atoms/meter-bar"
import { CoreBar } from "@/components/molecules/core-bar"
import { formatTemp } from "@/lib/format"
import type { Accel, Vpu } from "@/lib/types"

// vpuLine says what the video engine is doing: its open sessions by kind and
// the decoders' task rate, or idle.
export function vpuLine(v: Vpu): string {
  const parts = [
    v.decoding > 0 ? `decoding x${v.decoding}` : "",
    v.encoding > 0 ? `encoding x${v.encoding}` : "",
    v.processing > 0 ? `image processing x${v.processing}` : "",
  ].filter(Boolean)
  if (parts.length === 0) return "idle"
  return v.decodeTasksPerSec > 0 ? `${parts.join(", ")} - ${Math.round(v.decodeTasksPerSec)} decode tasks/s` : parts.join(", ")
}

export function vpuBusy(v: Vpu | null | undefined): boolean {
  return !!v && v.decoding + v.encoding + v.processing > 0
}

// AccelPanel is one accelerator (GPU or NPU): live load with its history
// window, clock and temperature, and per-core sparks when the device reports
// cores (the RK3588 NPU has three). A host without the counter gets a short
// note instead of an empty graph. Load is informational: the system status is
// judged on CPU and memory only.
export function AccelPanel({
  title,
  icon,
  accel,
  history,
  coreHistory,
  missing,
  testId,
  vpu,
  vpuHistory,
  bare,
}: {
  title: string
  icon: IconGlyph
  accel: Accel | null | undefined
  history: number[]
  coreHistory: number[][]
  missing: string
  testId: string
  // vpu: the hardware video engine, shown under the GPU (transcoding runs
  // there, not on the GPU, so the GPU load stays low while it works).
  vpu?: Vpu | null
  vpuHistory?: number[]
  // bare drops the card and the title, for a panel shown inside another card.
  bare?: boolean
}) {
  const Box = bare ? "div" : Panel
  return (
    <Box className="flex flex-col gap-3" data-testid={testId}>
      {/* Nothing in the header breaks mid-label: when the panel is narrow
          the readouts move to their own line as a group. */}
      <header className="flex flex-wrap items-center gap-x-2 gap-y-1">
        {!bare && <Icon icon={icon} size={20} className="shrink-0 text-brand" />}
        {!bare && <h2 className="whitespace-nowrap text-sm font-medium text-foreground">{title}</h2>}
        {(accel || vpu) && (
          <div className="ml-auto flex items-center gap-3 whitespace-nowrap">
            {vpuBusy(vpu) && (
              <span className="rounded-md bg-brand/10 px-1.5 py-0.5 text-xs font-medium text-brand" data-testid={`${testId}-vpu-busy`}>VPU active</span>
            )}
            {accel && (
              <span className="text-sm font-medium num text-foreground" data-testid={`${testId}-pct`}>
                {accel.pct}%
              </span>
            )}
            {accel && accel.freqMHz > 0 && <span className="text-xs num text-muted-foreground">{accel.freqMHz} MHz</span>}
            {accel && accel.tempC > 0 && (
              <span className="flex items-center gap-1 text-sm num text-muted-foreground">
                <Icon icon={ThermometerIcon} size={14} />
                {formatTemp(accel.tempC)}
              </span>
            )}
          </div>
        )}
      </header>

      {accel ? (
        <>
          <AreaGraph data={history} max={100} rows={3} yLabels={{ top: "100", bottom: "0" }} />
          <MeterBar pct={accel.pct} />
          {accel.cores.length > 1 && (
            <div className="grid grid-cols-[repeat(auto-fill,minmax(5.5rem,1fr))] gap-x-3 gap-y-2">
              {accel.cores.map((pct, i) => (
                <CoreBar key={i} index={i} pct={pct} history={coreHistory[i]} />
              ))}
            </div>
          )}
        </>
      ) : (
        <p className="text-sm text-muted-foreground">{missing}</p>
      )}
      {vpu && <VpuSection vpu={vpu} vpuHistory={vpuHistory} testId={testId} divided />}
    </Box>
  )
}

// VpuSection is the video engine's readout: what it is doing, its decode
// task rate over the window, and why that is the measure. Under the GPU
// panel (divided) or on its own.
export function VpuSection({ vpu, vpuHistory, testId, divided }: { vpu: Vpu; vpuHistory?: number[]; testId: string; divided?: boolean }) {
  const vpuPeak = Math.max(0, ...(vpuHistory ?? []))
  return (
    <div className={divided ? "flex flex-col gap-2 border-t border-line pt-3" : "flex flex-col gap-2"} data-testid={`${testId}-vpu`}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
        <h3 className="whitespace-nowrap text-sm font-medium text-foreground">Video engine (VPU)</h3>
        <span className="text-xs text-muted-foreground" data-testid={`${testId}-vpu-line`}>{vpuLine(vpu)}</span>
      </div>
      {/* Bars scale to the window peak; the scale is stated in words
          below rather than as labels on the bars. */}
      {vpuPeak > 0 && (
        <>
          <BarGraph data={vpuHistory ?? []} max={vpuPeak} rows={3} />
          <p className="text-2xs num text-muted-foreground" data-testid={`${testId}-vpu-peak`}>
            Scale 0 to {Math.round(vpuPeak)} decode tasks/s (the peak in this window)
          </p>
        </>
      )}
      <p className="text-2xs text-muted-foreground">
        Hardware decode and encode (Jellyfin RKMPP, for example) run here, not on the GPU. The kernel gives no busy percent for it: the graph is decode tasks per second.
      </p>
    </div>
  )
}
