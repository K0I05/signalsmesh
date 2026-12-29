import type { Reader } from '../reader'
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

// Every stored reading in a period, fetched a page at a time.
const MOST = 200000
export async function everyReading(reader: Reader, devices: string[], streams: string[], names: Record<string, string>, { from, to }: { from: number; to: number }, tz: string): Promise<Csv> {
  const out: Csv = [[...timeHead(tz), 'Device', 'Stream', 'Value']]
  for (const d of devices) {
    for (const s of streams) {
      let next = new Date(from).toISOString()
      let last = ''
      for (;;) {
        const page = await reader.points(d, s, next, new Date(to).toISOString(), 10000)
        // A page starts with the reading the one before it ended with.
        const fresh = page.length && page[0]!.ts === last ? page.slice(1) : page
        for (const p of fresh) out.push([...timeCells(p.ts, tz), names[d] ?? d, s, reading(p.value)])
        if (out.length > MOST) throw new Error('That is more than 200,000 readings. Choose a shorter period.')
        if (page.length < 10000) break
        next = last = page[page.length - 1]!.ts
      }
    }
  }
  return out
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
