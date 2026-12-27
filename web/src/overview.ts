import type { Dashboard, Widget } from './api'
import { scope } from './workspace'

// A map tile of a dashboard, which its option "overview" also puts on the
// Overview page.
export interface BoardMap {
  key: string
  board: Dashboard
  widget: Widget
  name: string
}

// mapsOf lists the map tiles of the dashboards that the picked workspace and
// what is inside it own, those of the picked one first.
export function mapsOf(boards: Dashboard[], current: string): BoardMap[] {
  return boards
    .filter((b) => scope.value.has(b.ownerWorkspace))
    .sort((a, b) => Number(b.ownerWorkspace === current) - Number(a.ownerWorkspace === current) || a.name.localeCompare(b.name))
    .flatMap((board) =>
      board.spec.widgets
        .filter((w) => w.type === 'map')
        .map((widget) => ({ key: `${board.id}/${widget.id}`, board, widget, name: widget.title && widget.title !== board.name ? `${board.name}: ${widget.title}` : board.name })),
    )
}
