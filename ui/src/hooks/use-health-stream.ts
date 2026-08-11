import { useEffect, useState } from "react"

import { openHealthStream } from "@/lib/api"
import { HEALTH_WINDOW, pushWindow } from "@/lib/health"
import type { HealthFrame } from "@/lib/types"

export interface HealthHistory {
  cpu: number[]
  mem: number[]
  cores: number[][]
  gpu: number[]
  npu: number[]
  npuCores: number[][]
  // vpu: the video engine's decode tasks per second (it has no busy percent).
  vpu: number[]
}

const EMPTY: HealthHistory = { cpu: [], mem: [], cores: [], gpu: [], npu: [], npuCores: [], vpu: [] }

// useHealthStream opens the System Health stream when the component mounts and
// closes it when it unmounts (the effect cleanup), so leaving the page drops the
// connection at once. Each frame shifts the CPU, memory and per-core windows
// left and appends the new sample on the right; GPU and NPU too when the host
// reports them. node picks the instance (see openHealthStream); a new node
// opens a new stream.
export function useHealthStream(size = HEALTH_WINDOW, node?: string | null) {
  const [frame, setFrame] = useState<HealthFrame | null>(null)
  const [history, setHistory] = useState<HealthHistory>(EMPTY)
  const [live, setLive] = useState(false)

  useEffect(() => {
    const close = openHealthStream({
      onFrame: (f) => {
        setFrame(f)
        setLive(true)
        setHistory((h) => ({
          cpu: pushWindow(h.cpu, f.cpuPct, size),
          mem: pushWindow(h.mem, f.memPct, size),
          cores: f.cores.map((c, i) => pushWindow(h.cores[i] ?? [], c, size)),
          gpu: f.gpu ? pushWindow(h.gpu, f.gpu.pct, size) : h.gpu,
          npu: f.npu ? pushWindow(h.npu, f.npu.pct, size) : h.npu,
          npuCores: f.npu ? f.npu.cores.map((c, i) => pushWindow(h.npuCores[i] ?? [], c, size)) : h.npuCores,
          vpu: f.vpu ? pushWindow(h.vpu, f.vpu.decodeTasksPerSec, size) : h.vpu,
        }))
      },
      onOpen: () => setLive(true),
      onError: () => setLive(false),
    }, node)
    return close
  }, [size, node])

  return { frame, history, live }
}
