// Messages for signs: from what someone types to MULTI, the markup of NTCIP
// 1203, and to what the sign will show, by the standard's rules.

// What smedge says about a sign, in its attributes "sign", "sign.font.<n>"
// and "sign.graphic.<n>".
export interface SignFile {
  number: number
  name: string
  width?: number
  height: number
  charSpacing?: number
  lineSpacing?: number
}
export interface SignInfo {
  width?: number
  height?: number
  charWidth?: number
  charHeight?: number
  beacons: boolean
  color: string
  font?: number
  fonts: SignFile[]
  graphics?: SignFile[]
  writable: boolean
}
export type Glyphs = Record<string, string> // "<width>:<bitmap in base64>" by character
export interface Picture {
  png?: string
  tint?: boolean
}

export interface Draft {
  text: string // an empty line starts a new page
  font: number
  align: 'left' | 'center' | 'right'
  graphic: number // 0 for none
  side: 'left' | 'right'
}

export interface Page {
  lit: [x: number, y: number][] // the pixels of the text
  graphic?: { number: number; x: number; y: number; w: number; h: number }
}
export interface Composed {
  multi: string
  pages: Page[] // empty when the sign's size or font isn't known
  problems: string[]
}

const JUSTIFY = { left: 2, center: 3, right: 4 }
const GAP = 2 // pixels between a graphic and the text

// Characters that keyboards and phones put in for plain ones.
const plain = (s: string) =>
  s.replace(/\r\n?/g, '\n').replace(/[‘’]/g, "'").replace(/[“”]/g, '"').replace(/[–—]/g, '-').replace(/…/g, '...').replace(/[\t\u00a0]/g, ' ')

const glyphOf = (glyphs: Glyphs, c: string) => {
  const [width, bits] = (glyphs[c] ?? '0:').split(':') as [string, string]
  return { width: Number(width), bits }
}
const name = (n: number) => `Font ${n}`

export function compose(info: SignInfo, draft: Draft, glyphs: Glyphs | undefined): Composed {
  const pages = plain(draft.text)
    .split(/\n[ ]*\n/)
    .map((p) => p.split('\n').map((l) => l.trim()).filter(Boolean))
    .filter((p) => p.length)
  const problems = new Set<string>()
  const W = info.width ?? 0
  const H = info.height ?? 0
  const graphic = info.graphics?.find((g) => g.number === draft.graphic)
  const gw = graphic?.width ?? 0

  // The text beside a graphic goes in a rectangle of its own.
  let place = ''
  let room = { x: 0, w: W }
  let at: Page['graphic']
  if (graphic) {
    const alone = !pages.length
    const x = alone ? Math.floor((W - gw) / 2) : draft.side === 'left' ? 0 : W - gw
    const y = Math.floor((H - graphic.height) / 2)
    at = { number: graphic.number, x, y, w: gw, h: graphic.height }
    if (x < 0 || y < 0) problems.add('The graphic is larger than the sign.')
    place = `[g${graphic.number},${x + 1},${y + 1}]`
    if (!alone) {
      room = { x: draft.side === 'left' ? gw + GAP : 0, w: W - gw - GAP }
      if (room.w < 1) problems.add('The graphic leaves no room for text.')
      place += `[tr${room.x + 1},1,${room.w},${H}]`
    }
  }
  const font = info.fonts.find((f) => f.number === draft.font)
  const start = pages.length ? `[jl${JUSTIFY[draft.align]}][jp3]${font && font.number !== info.font ? `[fo${font.number}]` : ''}` : ''
  // Lines move closer together where that makes them fit.
  const usual = info.charHeight ? 0 : (font?.lineSpacing ?? 0)
  const gapOf = (lines: number) => {
    const most = H && font && lines > 1 ? Math.floor((H - lines * font.height) / (lines - 1)) : usual
    return most > 0 ? Math.min(usual, most) : usual
  }
  const escaped = pages.map((p) => {
    const gap = gapOf(p.length)
    return place + p.join('\n').replace(/[[\]]/g, '$&$&').replace(/\n/g, gap < usual ? `[nl${gap}]` : '[nl]')
  })
  const multi = start + (escaped.join('[np]') || place)

  const all = [...new Set(pages.flat().join(''))]
  const foreign = all.filter((c) => !/[ -~\u00a1-\u00ff]/.test(c))
  if (foreign.length) problems.add(`Signs can't show ${foreign.join(' ')}`)
  const drawable = !!W && !!H && (!pages.length || (!!font && !!glyphs && Object.keys(glyphs).length > 0))
  if (!drawable) return { multi, pages: [], problems: [...problems] }

  const out: Page[] = []
  for (const lines of pages) {
    const page: Page = { lit: [], graphic: at }
    out.push(page)
    const height = font!.height
    const lineGap = gapOf(lines.length)
    const gap = info.charWidth ? 0 : (font!.charSpacing ?? 0)
    const total = lines.length * height + (lines.length - 1) * lineGap
    if (total > H) {
      const fit = Math.floor((H + Math.min(usual, 1)) / (height + Math.min(usual, 1)))
      problems.add(fit ? `Only ${fit} ${fit === 1 ? 'line fits' : 'lines fit'} on a page in this font. Leave an empty line to start another page.` : 'This font is higher than the sign.')
    }
    let top = Math.floor((H - total) / 2)
    if (info.charHeight) top -= top % info.charHeight
    for (const line of lines) {
      const chars = [...line].map((c) => ({ c, ...glyphOf(glyphs!, c) }))
      const missing = [...new Set(chars.filter((g) => !g.width).map((g) => g.c))].filter((c) => !foreign.includes(c))
      if (missing.length) problems.add(`${name(font!.number)} has no ${missing.map((c) => (c === ' ' ? 'space' : c)).join(' ')}`)
      const width = chars.reduce((n, g) => n + g.width, 0) + gap * (chars.length - 1)
      if (width > room.w && room.w > 0) {
        const over = info.charWidth ? `${Math.ceil((width - room.w) / info.charWidth)} characters` : `${width - room.w} pixels`
        problems.add(`“${line}” is ${over} too wide.`)
      }
      let left = draft.align === 'left' ? 0 : draft.align === 'right' ? room.w - width : Math.floor((room.w - width) / 2)
      if (info.charWidth) left -= left % info.charWidth
      let x = room.x + left
      for (const g of chars) {
        const bits = atob(g.bits)
        for (let i = 0; i < g.width * height; i++)
          if ((bits.charCodeAt(i >> 3) >> (7 - (i & 7))) & 1) page.lit.push([x + (i % g.width), top + Math.floor(i / g.width)])
        x += g.width + gap
      }
      top += height + lineGap
    }
  }
  if (!pages.length) out.push({ lit: [], graphic: at })
  return { multi, pages: out, problems: [...problems] }
}

// What a MULTI message says on one line, for lists.
export function summary(multi: string): string {
  return multi
    .replace(/\[\[/g, '\u0001').replace(/\]\]/g, '\u0002')
    .replace(/\[np\]/gi, ' / ').replace(/\[nl\d*\]/gi, ' ')
    .replace(/\[g(\d+)[^\]]*\]/gi, '(graphic $1) ')
    .replace(/\[[^\]]*\]/g, '')
    .replace(/\u0001/g, '[').replace(/\u0002/g, ']')
    .replace(/ +/g, ' ')
    .trim()
}
