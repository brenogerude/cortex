import { useEffect, useState } from "react"

import { Panel } from "@/components/atoms/panel"
import { ChevronLeftIcon, ChevronRightIcon, Icon } from "@/lib/icons"
import { cn } from "@/lib/utils"

// formatTime renders the local time as "1:00 p.m" (12-hour, lowercase meridiem
// with periods, no leading zero on the hour).
function formatTime(d: Date): string {
  const meridiem = d.getHours() >= 12 ? "p.m" : "a.m"
  const hour12 = d.getHours() % 12 || 12
  const minutes = String(d.getMinutes()).padStart(2, "0")
  return `${hour12}:${minutes} ${meridiem}`
}

// formatDate renders "Thursday, July 16, 2026".
function formatDate(d: Date): string {
  return d.toLocaleDateString("en-US", {
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
  })
}

const WEEKDAYS = ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"]

// monthGrid is the weeks of a month as day numbers, Sunday first, with null
// for the days before the 1st and after the last day.
export function monthGrid(year: number, month: number): (number | null)[][] {
  const first = new Date(year, month, 1).getDay()
  const days = new Date(year, month + 1, 0).getDate()
  const cells: (number | null)[] = [...Array<null>(first).fill(null), ...Array.from({ length: days }, (_, i) => i + 1)]
  while (cells.length % 7 !== 0) cells.push(null)
  const weeks: (number | null)[][] = []
  for (let i = 0; i < cells.length; i += 7) weeks.push(cells.slice(i, i + 7))
  return weeks
}

// DateCard is the dashboard clock: the current time large, today's date
// beneath it, then the month as a calendar with today marked. The arrows page
// through months; the month name brings the calendar back to today. Re-ticks
// every second so the minute stays honest.
export function DateCard() {
  const [now, setNow] = useState(() => new Date())
  const [shown, setShown] = useState(() => ({ year: now.getFullYear(), month: now.getMonth() }))
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 1000)
    return () => clearInterval(id)
  }, [])

  const page = (d: number) => setShown(({ year, month }) => {
    const m = new Date(year, month + d, 1)
    return { year: m.getFullYear(), month: m.getMonth() }
  })
  const isThisMonth = shown.year === now.getFullYear() && shown.month === now.getMonth()
  const title = new Date(shown.year, shown.month, 1).toLocaleDateString("en-US", { month: "long", year: "numeric" })
  const nav = "inline-flex size-7 items-center justify-center rounded-full text-muted-foreground outline-none transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"

  return (
    <Panel className="flex flex-col gap-4" data-testid="date-card">
      <div>
        <p className="num text-3xl font-medium tracking-tight text-foreground">{formatTime(now)}</p>
        <p className="text-sm text-muted-foreground">{formatDate(now)}</p>
      </div>

      <div className="flex flex-col gap-2 border-t border-line pt-3">
        <div className="flex items-center justify-between gap-2">
          <button type="button" aria-label="Previous month" onClick={() => page(-1)} className={nav}>
            <Icon icon={ChevronLeftIcon} size={16} />
          </button>
          <button type="button" onClick={() => setShown({ year: now.getFullYear(), month: now.getMonth() })}
            disabled={isThisMonth} title={isThisMonth ? undefined : "Back to today"} data-testid="calendar-title"
            className="rounded-lg px-2 py-1 text-sm font-medium text-foreground outline-none transition-colors enabled:hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50">
            {title}
          </button>
          <button type="button" aria-label="Next month" onClick={() => page(1)} className={nav}>
            <Icon icon={ChevronRightIcon} size={16} />
          </button>
        </div>
        <table className="w-full table-fixed text-center text-xs" aria-label={title}>
          <thead>
            <tr>
              {WEEKDAYS.map((d) => (
                <th key={d} scope="col" className="pb-1 text-2xs font-medium text-muted-foreground">{d}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {monthGrid(shown.year, shown.month).map((week, i) => (
              <tr key={i}>
                {week.map((day, j) => {
                  const today = isThisMonth && day === now.getDate()
                  return (
                    <td key={j} className="p-0.5">
                      {day && (
                        <span aria-current={today ? "date" : undefined}
                          className={cn(
                            "num mx-auto flex size-7 items-center justify-center rounded-full",
                            today ? "bg-brand font-medium text-white" : j === 0 || j === 6 ? "text-muted-foreground" : "text-foreground",
                          )}>
                          {day}
                        </span>
                      )}
                    </td>
                  )
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Panel>
  )
}
