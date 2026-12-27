// Helpers for the diagram (SCADA) widget: making an uploaded SVG safe to
// show, and the small rule language bindings use.

export interface Binding {
  element: string
  stream: string
  action: 'text' | 'fill' | 'stroke' | 'visible' | 'level' | 'spin' | 'flow'
  rules?: string
  min?: number
  max?: number
  unit?: string // for text: overrides the tile's unit
}
export interface Click {
  element: string
  command?: string
  params?: Record<string, unknown>
  confirm?: boolean
  ttl?: string // how long the device has to collect it
  // Opens a page of the dashboard instead of sending a command.
  page?: string
  set?: Record<string, string>
}

// Elements allowed in a diagram. Anything else (script, foreignObject,
// style sheets, links, unknown editor metadata) is removed with its content.
const ALLOWED = new Set(
  [
    'svg', 'g', 'path', 'rect', 'circle', 'ellipse', 'line', 'polyline', 'polygon', 'text', 'tspan',
    'textPath', 'defs', 'linearGradient', 'radialGradient', 'stop', 'title', 'desc', 'use', 'symbol',
    'clipPath', 'mask', 'pattern', 'marker', 'image', 'filter', 'feGaussianBlur', 'feOffset',
    'feBlend', 'feColorMatrix', 'feMerge', 'feMergeNode', 'feFlood', 'feComposite', 'feDropShadow',
  ].map((t) => t.toLowerCase()),
)
const SAFE_IMAGE = /^data:image\/(png|jpe?g|gif|webp);base64,[a-z0-9+/=\s]+$/i

// sanitizeSvg parses SVG text and returns a cleaned <svg> element plus the
// ids of its elements, or throws if the text is not SVG.
export function sanitizeSvg(text: string): { svg: SVGSVGElement; ids: string[] } {
  const doc = new DOMParser().parseFromString(text, 'image/svg+xml')
  const root = doc.documentElement
  if (doc.getElementsByTagName('parsererror').length || root.nodeName.toLowerCase() !== 'svg') {
    throw new Error('That is not a valid SVG file.')
  }
  const ids: string[] = []
  const clean = (el: Element) => {
    // Comments and processing instructions are read differently by an HTML
    // parser, which can turn their text into elements.
    for (const node of Array.from(el.childNodes)) {
      if (node.nodeType === Node.CDATA_SECTION_NODE) node.replaceWith(doc.createTextNode(node.nodeValue ?? ''))
      else if (node.nodeType !== Node.ELEMENT_NODE && node.nodeType !== Node.TEXT_NODE) node.remove()
    }
    for (const child of Array.from(el.children)) {
      if (!ALLOWED.has(child.localName.toLowerCase()) || child.namespaceURI !== 'http://www.w3.org/2000/svg') {
        child.remove()
        continue
      }
      clean(child)
    }
    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase()
      const value = attr.value.trim()
      const local = name.includes(':') ? name.split(':').pop()! : name
      let ok = !name.startsWith('on') && !/javascript:|vbscript:|data:text/i.test(value)
      if (local === 'href') {
        ok = value.startsWith('#') || (el.localName === 'image' && SAFE_IMAGE.test(value))
      } else if (name === 'style' || /url\(/i.test(value)) {
        // Only references inside the picture: url(#gradient), never a fetch.
        ok = ok && !/url\(\s*['"]?\s*[^#\s'")]/i.test(value) && !/@import|expression\(/i.test(value)
      }
      if (!ok) el.removeAttribute(attr.name)
    }
    if (el.id) ids.push(el.id)
  }
  clean(root)
  const svg = document.importNode(root, true) as unknown as SVGSVGElement
  svg.setAttribute('width', '100%')
  svg.setAttribute('height', '100%')
  if (!svg.getAttribute('viewBox')) {
    const w = parseFloat(root.getAttribute('width') ?? '')
    const h = parseFloat(root.getAttribute('height') ?? '')
    if (w > 0 && h > 0) svg.setAttribute('viewBox', `0 0 ${w} ${h}`)
  }
  return { svg, ids: ids.filter((id) => id !== svg.id).sort() }
}

export interface Rule {
  op: '>' | '>=' | '<' | '<=' | '=' | '!=' | 'default'
  value?: number | string | boolean
  color?: string
  label?: string // words shown by a status tile
}

// parseRules reads "> 80 red, <= 10 #36c, = true green, default gray". A
// rule can end in words for status tiles: = true green "Running".
export function parseRules(text = ''): Rule[] {
  const out: Rule[] = []
  if ((text.split('"').length - 1) % 2) throw new Error('A quote is not closed')
  for (const part of text.match(/(?:"[^"]*"|[^,"])+/g) ?? []) {
    let p = part.trim()
    if (!p) continue
    let label: string | undefined
    const words = /^(.*\S)\s+"([^"]*)"$/.exec(p)
    if (words && !/^(>=|<=|!=|==|=|>|<)$/.test(words[1]!)) [, p, label] = words as unknown as [string, string, string]
    const d = /^default(?:\s+(\S+))?$/i.exec(p)
    if (d) {
      out.push({ op: 'default', color: d[1], label })
      continue
    }
    const m = /^(>=|<=|!=|==|=|>|<)\s*("[^"]*"|\S+)(?:\s+(\S+))?$/.exec(p)
    if (!m) throw new Error(`Cannot read the rule "${p}"`)
    const raw = m[2]!
    let value: number | string | boolean = raw.replace(/^"|"$/g, '')
    if (raw === 'true' || raw === 'false') value = raw === 'true'
    else if (!raw.startsWith('"') && raw !== '' && !Number.isNaN(Number(raw))) value = Number(raw)
    out.push({ op: (m[1] === '==' ? '=' : m[1]) as Rule['op'], value, color: m[3], label })
  }
  return out
}

const truthy = (v: unknown) => v === true || (typeof v === 'number' && v !== 0) || v === 'true' || v === 'on'

// match returns the first rule that applies to v, if any.
export function match(rules: Rule[], v: unknown): Rule | undefined {
  for (const r of rules) {
    if (r.op === 'default') return r
    if (v === undefined || v === null) continue
    const a = typeof v === 'boolean' && typeof r.value === 'number' ? Number(v) : v
    const b = r.value
    if (typeof a === 'number' && typeof b === 'number') {
      const hit = { '>': a > b, '>=': a >= b, '<': a < b, '<=': a <= b, '=': a === b, '!=': a !== b }[r.op]
      if (hit) return r
    } else if (r.op === '=' || r.op === '!=') {
      const eq = typeof b === 'boolean' ? truthy(a) === b : String(a) === String(b)
      if (eq === (r.op === '=')) return r
    }
  }
  return undefined
}

// shown decides visibility and spinning: the rules if there are any,
// otherwise whether the value is "on".
export function shown(rules: Rule[], v: unknown): boolean {
  return rules.length ? match(rules, v) !== undefined && match(rules, v)!.op !== 'default' : truthy(v)
}
