// Turns the guides in docs/ and the reference in README.md into the Help pages
// of the app, so that both have one source and the help works without the
// internet. The build stops when a link, a picture, a guide or a topic that the
// app refers to is missing.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, normalize, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import MarkdownIt from 'markdown-it'
import type { Plugin } from 'vite'

const WEB = dirname(fileURLToPath(import.meta.url))
const ROOT = join(WEB, '..')
const REPO = 'https://github.com/K0I05/signalsmesh/blob/main/'
// Parts of the README for people who work on the code, not with the app.
const LEFT_OUT = ['Guides', 'Layout', 'Tests', 'Load testing', 'License']
const SPLIT = 200 // lines; a longer part of the README becomes a page per section

interface Page {
  slug: string
  title: string
  about: string
  text: string
  file: string
  anchor?: string // of the heading in the README that became the title
}
interface Built {
  groups: { title: string; pages: { slug: string; title: string; about: string }[] }[]
  headings: Record<string, { id: string; text: string; level: number }[]>
  html: Record<string, string>
  images: string[]
}

const md = new MarkdownIt({ html: true })

// The same names that GitHub gives to headings, so links work in both places.
const anchorOf = (text: string) =>
  text
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{N}_\- ]/gu, '')
    .replace(/ /g, '-')
const escape = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

// Headings of a Markdown text with their lines, without those inside code.
function headingsOf(text: string) {
  const seen = new Map<string, number>()
  let code = false
  return text.split('\n').flatMap((line, at) => {
    if (/^\s*```/.test(line)) code = !code
    const m = code ? null : /^(#+) (.*)/.exec(line)
    if (!m) return []
    const plain = anchorOf(m[2]!)
    const n = seen.get(plain) ?? 0
    seen.set(plain, n + 1)
    return [{ at, level: m[1]!.length, text: m[2]!.trim(), id: n ? `${plain}-${n}` : plain }]
  })
}

// The README, a page for each part and for each section of the long ones.
function reference(): Page[] {
  const text = readFileSync(join(ROOT, 'README.md'), 'utf8')
  const lines = text.split('\n')
  const heads = headingsOf(text)
  const ends = (i: number, level: number) => heads.slice(i + 1).find((h) => h.level <= level)?.at ?? lines.length
  const starts: number[] = []
  let long = false
  heads.forEach((h, i) => {
    if (h.level === 2) {
      long = ends(i, 2) - h.at > SPLIT
      starts.push(i)
    } else if (h.level === 3 && long) starts.push(i)
  })
  return starts.flatMap((i, n) => {
    const h = heads[i]!
    if (h.level === 2 && LEFT_OUT.includes(h.text)) return []
    const next = starts[n + 1]
    const end = next === undefined ? lines.length : heads[next]!.at
    return [{ slug: `ref-${h.id}`, title: h.text, about: '', text: lines.slice(h.at + 1, end).join('\n'), file: 'README.md', anchor: h.id }]
  })
}

function build(): Built {
  const problems: string[] = []
  const index = readFileSync(join(ROOT, 'docs/README.md'), 'utf8')
  // Each heading of the index with a table of guides is a group.
  const groups: { title: string; pages: Page[] }[] = []
  for (const line of index.split('\n')) {
    const h = /^#{2,3} (.*)/.exec(line)
    if (h) groups.push({ title: h[1]!.trim(), pages: [] })
    const g = /^\| \[([^\]]+)\]\(([\w-]+)\.md\)(?:<br>([^|]*))?/.exec(line)
    if (g && groups.length) {
      const file = `docs/${g[2]}.md`
      if (!existsSync(join(ROOT, file))) problems.push(`docs/README.md lists ${file}, which does not exist`)
      else groups.at(-1)!.pages.push({ slug: g[2]!, title: g[1]!, about: (g[3] ?? '').trim(), text: readFileSync(join(ROOT, file), 'utf8'), file })
    }
  }
  const guides = groups.filter((g) => g.pages.length)
  const listed = new Set(guides.flatMap((g) => g.pages.map((p) => p.slug)))
  for (const f of readdirSync(join(ROOT, 'docs')))
    if (f.endsWith('.md') && f !== 'README.md' && !listed.has(f.slice(0, -3))) problems.push(`docs/${f} is not in a table of docs/README.md, so nobody would find it in the help`)
  guides.push({ title: 'Reference', pages: reference() })
  const pages = guides.flatMap((g) => g.pages)

  // Where each heading of each file ended up.
  const home = new Map<string, { slug: string; id: string }>()
  for (const p of pages) {
    if (p.anchor) home.set(`README.md#${p.anchor}`, { slug: p.slug, id: '' })
    else home.set(p.file, { slug: p.slug, id: '' })
    for (const h of headingsOf(p.text)) home.set(`${p.file}#${h.id}`, { slug: p.slug, id: h.id })
  }

  const images: string[] = []
  const picture = (from: Page, src: string) => {
    if (/^(https?|data):/.test(src)) problems.push(`${from.file} shows a picture from the internet: ${src}`)
    const file = normalize(join(ROOT, dirname(from.file), src))
    if (!existsSync(file)) problems.push(`${from.file} shows ${src}, which does not exist`)
    let i = images.indexOf(file)
    if (i < 0) i = images.push(file) - 1
    return `%%IMAGE${i}%%`
  }
  const target = (from: Page, href: string) => {
    if (/^(https?|mailto):/.test(href)) return href
    const [path = '', hash = ''] = href.split('#')
    const file = path ? relative(ROOT, normalize(join(ROOT, dirname(from.file), path))) : from.file
    const at = home.get(hash ? `${file}#${hash}` : file)
    if (at) return `/help/${at.slug}${at.id ? '#' + at.id : ''}`
    if (file === 'docs/README.md') return '/help'
    if (!existsSync(join(ROOT, file))) problems.push(`${from.file} links to ${href}, which does not exist`)
    else if (hash && file.endsWith('.md') && !headingsOf(readFileSync(join(ROOT, file), 'utf8')).some((h) => h.id === hash)) problems.push(`${from.file} links to ${href}, but there is no such heading`)
    return REPO + file + (hash ? '#' + hash : '')
  }

  const headings: Built['headings'] = {}
  const html: Built['html'] = {}
  for (const p of pages) {
    const names = headingsOf(p.text)
    let n = 0
    const tokens = md.parse(p.text, {})
    const out: typeof tokens = []
    for (let i = 0; i < tokens.length; i++) {
      const t = tokens[i]!
      if (t.type === 'heading_open') {
        const h = names[n++]
        if (h?.level === 1) {
          i += 2 // the page shows its own title
          continue
        }
        if (h) t.attrSet('id', h.id)
      }
      out.push(t)
    }
    const link = (href: string) => {
      const to = target(p, href)
      return to.startsWith('/help') ? `href="${to}"` : `href="${to}" target="_blank" rel="noopener"`
    }
    html[p.slug] = md.renderer
      .render(out, md.options, {})
      .replace(/<!--.*?-->/gs, '')
      .replace(/href="([^"]*)"/g, (_, href: string) => link(href))
      .replace(/<img src="([^"]*)"/g, (_, src: string) => `<img loading="lazy" src="${picture(p, src)}"`)
      .replace(/<table>/g, '<div class="help-table"><table>')
      .replace(/<\/table>/g, '</table></div>')
    headings[p.slug] = names.filter((h) => h.level > 1 && h.level < 5).map((h) => ({ id: h.id, level: h.level, text: h.text.replace(/\[([^\]]*)\]\([^)]*\)/g, '$1').replace(/[`*]/g, '') }))
  }

  // Every topic that the app itself points to.
  const walk = (dir: string): string[] => readdirSync(dir).flatMap((f) => (statSync(join(dir, f)).isDirectory() ? walk(join(dir, f)) : [join(dir, f)]))
  for (const f of walk(join(WEB, 'src')).filter((x) => /\.(vue|ts)$/.test(x)))
    for (const m of readFileSync(f, 'utf8').matchAll(/(?: help="|\bhelp: '|\btopic\(')([\w-]+)(?:#([\w-]+))?["']/g))
      if (!html[m[1]!] || (m[2] && !headings[m[1]!]!.some((h) => h.id === m[2]))) problems.push(`${relative(ROOT, f)} points to the help topic ${m[1]}${m[2] ? '#' + m[2] : ''}, which does not exist`)

  if (problems.length) throw new Error('The help cannot be built:\n- ' + [...new Set(problems)].join('\n- '))
  return { groups: guides.map((g) => ({ title: g.title, pages: g.pages.map(({ slug, title, about }) => ({ slug, title: title.replace(/`/g, ''), about: escape(about) === about ? about : '' })) })), headings, html, images }
}

export function help(): Plugin {
  let built: Built | undefined
  const watched = () => [join(ROOT, 'README.md'), ...readdirSync(join(ROOT, 'docs')).filter((f) => f.endsWith('.md')).map((f) => join(ROOT, 'docs', f))]
  return {
    name: 'signalsmesh-help',
    buildStart() {
      built = build()
      watched().forEach((f) => this.addWatchFile(f))
    },
    resolveId: (id) => (id === 'virtual:help-index' || id === 'virtual:help-pages' ? '\0' + id : undefined),
    load(id) {
      if (!id.startsWith('\0virtual:help-')) return
      built ??= build()
      if (id === '\0virtual:help-index') return `export const groups = ${JSON.stringify(built.groups)}\nexport const headings = ${JSON.stringify(built.headings)}`
      return [
        ...built.images.map((f, i) => `import i${i} from ${JSON.stringify(f + '?url&no-inline')}`),
        `const images = [${built.images.map((_, i) => 'i' + i).join(', ')}]`,
        `const raw = ${JSON.stringify(built.html)}`,
        'export const pages = Object.fromEntries(Object.entries(raw).map(([k, v]) => [k, v.replace(/%%IMAGE(\\d+)%%/g, (_, n) => images[n])]))',
      ].join('\n')
    },
    handleHotUpdate({ file, server }) {
      if (!watched().includes(normalize(file))) return
      built = undefined
      server.moduleGraph.invalidateAll()
      server.ws.send({ type: 'full-reload' })
    },
  }
}
