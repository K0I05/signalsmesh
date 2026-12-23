import { wall } from './timerange'

// A tile's data as rows of cells, the first row being the headings.
export type Cell = string | number | boolean | null | undefined
export type Csv = Cell[][]
// Tiles that can be downloaded offer these on their component.
export interface CsvTile {
  csv: () => Csv
  everything?: () => Promise<Csv> // every stored reading, not only what is drawn
}

function cell(v: Cell): string {
  if (v === null || v === undefined) return ''
  if (typeof v !== 'string') return String(v)
  // A spreadsheet would run text like =HYPERLINK(...) as a formula. Names and
  // text readings come from other people, so such text gets a leading quote.
  const t = /^[=+\-@\t\r]/.test(v) && Number.isNaN(Number(v)) ? `'${v}` : v
  return /[",\r\n]/.test(t) ? `"${t.replace(/"/g, '""')}"` : t
}
export const toCsv = (rows: Csv) => rows.map((r) => r.map(cell).join(',')).join('\r\n') + '\r\n'

// Any reading as a cell; objects are written as JSON.
export const reading = (v: unknown): Cell => (v === undefined || v === null || ['string', 'number', 'boolean'].includes(typeof v) ? (v as Cell) : JSON.stringify(v))

// A time twice: the wall clock a spreadsheet understands, and the exact instant.
export const timeHead = (tz: string) => [`Time (${tz})`, 'Time (UTC)']
export function timeCells(ts: number | string | undefined, tz: string): Cell[] {
  if (ts === undefined) return ['', '']
  const d = new Date(ts)
  const w = wall(d.getTime(), tz)
  const p = (n: number) => String(n).padStart(2, '0')
  return [`${w.y}-${p(w.m)}-${p(w.d)} ${p(w.h)}:${p(w.mi)}:${p(w.s)}`, d.toISOString()]
}

export function download(name: string, rows: Csv) {
  // The mark at the start makes Excel read the file as UTF-8.
  const url = URL.createObjectURL(new Blob(['\ufeff', toCsv(rows)], { type: 'text/csv;charset=utf-8' }))
  const a = document.createElement('a')
  a.href = url
  a.download = `${name.replace(/[^\p{L}\p{N}._ -]+/gu, ' ').replace(/\s+/g, ' ').trim() || 'tile'}.csv`
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 10000)
}
