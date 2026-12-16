import { createContext, useContext } from "react"

import { usageSeries, type UsageSeries } from "@/lib/containers"
import type { ContainerUsage } from "@/lib/types"

// UsageContext carries the page's readings to every row and sheet.
export const UsageContext = createContext<ContainerUsage[]>([])

// useSeries is what the containers ids use together, over the last minutes.
export function useSeries(ids: string[]): UsageSeries {
  return usageSeries(useContext(UsageContext), ids)
}
