import { ref } from 'vue'
import { MENU } from './menu'

// The guides of docs/ and the reference in README.md, inside the app.
// help-plugin.ts makes them when the app is built, and checks every topic
// that is named here with topic(), help: '…' or help="…".
//
// A topic is a guide, with the heading to start at: alarms#make-a-rule.
export const topic = (t: string) => t

// The open guide beside the page. docked: next to it, so both can be used;
// otherwise over a dialog, which lets nothing outside it be used.
export const helpAt = ref<{ topic: string; docked: boolean } | null>(null)
export function openHelp(t: string) {
  const over = [...document.querySelectorAll('dialog[open]')].some((d) => d.matches(':modal') && !d.classList.contains('help-panel'))
  helpAt.value = { topic: t, docked: !over }
}
export const closeHelp = () => (helpAt.value = null)

export function topicFor(path: string) {
  if (path === '/account') return topic('finding-your-way#your-account')
  const pages = MENU.flatMap((g) => g.pages)
  return (pages.find((p) => p.to === path) ?? pages.find((p) => p.to !== '/' && path.startsWith(p.to + '/')))?.help ?? topic('finding-your-way')
}

// What stands under one heading, down to the next one of its level, as HTML.
export function sectionOf(html: string, id: string): string {
  const start = new RegExp(`<h([2-6]) id="${id}">`).exec(html)
  if (!start) return html
  const rest = html.slice(start.index)
  const end = new RegExp(`<h[2-${start[1]}] id=`).exec(rest.slice(1))
  return end ? rest.slice(0, end.index + 1) : rest
}

export interface Section {
  slug: string
  page: string // title of the guide
  id: string
  title: string
  text: string
}
// The guides cut at their headings, to search in.
export function sectionsOf(pages: Record<string, string>, titles: Record<string, string>): Section[] {
  const plain = (html: string) => (new DOMParser().parseFromString(html.replace(/<(\/(td|th|li|p|tr|h\d|pre)|br)>/g, ' $&'), 'text/html').body.textContent ?? '').replace(/\s+/g, ' ').trim()
  return Object.entries(pages).flatMap(([slug, html]) =>
    html.split(/(?=<h[2-6] id=")/).map((part) => {
      const h = /^<h[2-6] id="([^"]+)">(.*?)<\/h\d>/s.exec(part)
      return { slug, page: titles[slug]!, id: h?.[1] ?? '', title: h ? plain(h[2]!) : titles[slug]!, text: plain(h ? part.slice(h[0].length) : part) }
    }),
  )
}

export interface Hit extends Section {
  snippet: { text: string; hit: boolean }[]
}
const SMALL = new Set('a an and the of to in on at for is are do does did how what why when where which who i my me we our can with it its be from or this that'.split(' '))
// At the start of a word. A short one has to be the whole word, so that "no" does not find "node".
const pattern = (w: string) => `(?<![\\p{L}\\p{N}])${w.replace(/[$-]/g, '\\$&')}${w.length < 4 ? 's?(?![\\p{L}\\p{N}])' : ''}`
export function search(sections: Section[], query: string): Hit[] {
  const all = query.toLowerCase().match(/[\p{L}\p{N}_$-]+/gu) ?? []
  const some = all.filter((w) => !SMALL.has(w))
  // Without plural endings, so that "alarms" finds "alarm".
  const words = (some.length ? some : all).map((w) => (w.length > 4 ? w.replace(/(?<!s)s$/, '') : w))
  if (!words.length) return []
  const tests = new Map(words.map((w) => [w, new RegExp(pattern(w), 'gu')]))
  const count = (text: string, w: string) => (text.includes(w) ? (text.match(tests.get(w)!)?.length ?? 0) : 0)
  return sections
    .flatMap((s) => {
      const title = s.title.toLowerCase()
      const page = s.page.toLowerCase()
      const text = s.text.toLowerCase()
      let score = s.slug === 'design' ? -25 : s.slug.startsWith('ref-') ? 0 : 6 // the guides explain, the reference lists
      let found = 0
      for (const w of words) {
        // A word counts more in a short text than somewhere in a long one.
        const often = count(text, w)
        const points = (count(title, w) ? 12 : 0) + (count(page, w) ? 4 : 0) + (often ? 2 + Math.min(6, (often * 600) / (text.length + 100)) : 0)
        if (points) found++
        score += points
      }
      if (!found || found < Math.ceil(words.length * 0.6)) return []
      score += (found / words.length) * 30
      if (title.includes(query.trim().toLowerCase())) score += 15
      return [{ s, score }]
    })
    .sort((a, b) => b.score - a.score)
    .slice(0, 30)
    .map(({ s }) => ({ ...s, snippet: snippet(s.text, words) }))
}
function snippet(text: string, words: string[]): Hit['snippet'] {
  const low = text.toLowerCase()
  const at = Math.min(...words.map((w) => low.search(new RegExp(pattern(w), 'u'))).filter((i) => i >= 0), text.length)
  const from = at === text.length ? 0 : Math.max(0, text.lastIndexOf(' ', Math.max(0, at - 60)) + 1)
  const part = text.slice(from, from + 220)
  const cut = new RegExp(`(${words.map(pattern).join('|')})`, 'giu')
  return [
    ...(from ? [{ text: '… ', hit: false }] : []),
    ...part.split(cut).map((t, i) => ({ text: t, hit: i % 2 === 1 })),
    ...(from + 220 < text.length ? [{ text: ' …', hit: false }] : []),
  ].filter((p) => p.text)
}
