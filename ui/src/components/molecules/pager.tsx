import { Button } from "@/components/ui/button"
import { ChevronLeftIcon, ChevronRightIcon, Icon } from "@/lib/icons"

// Pager is the footer of a paginated list: the rows on screen out of the
// total, and previous / next around "page / pages". It hides itself when
// everything fits on one page.
export function Pager({
  view,
  total,
  onPage,
  testId,
}: {
  view: { page: number; pages: number; from: number; to: number }
  total: number
  onPage: (page: number) => void
  testId?: string
}) {
  if (view.pages <= 1) return null
  return (
    <footer className="flex items-center justify-between gap-2 text-xs text-muted-foreground" data-testid={testId}>
      <span className="num">
        {view.from}-{view.to} of {total}
      </span>
      <div className="flex items-center gap-1">
        <Button variant="ghost" size="icon-sm" aria-label="Previous page" disabled={view.page === 0} onClick={() => onPage(view.page - 1)}>
          <Icon icon={ChevronLeftIcon} size={15} />
        </Button>
        <span className="num min-w-12 text-center">
          {view.page + 1} / {view.pages}
        </span>
        <Button variant="ghost" size="icon-sm" aria-label="Next page" disabled={view.page >= view.pages - 1} onClick={() => onPage(view.page + 1)}>
          <Icon icon={ChevronRightIcon} size={15} />
        </Button>
      </div>
    </footer>
  )
}
