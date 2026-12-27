<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import type { DashboardPage, DashboardVariable } from '../api'
import { useReader } from '../reader'
import { parseRules, sanitizeSvg, type Binding, type Click } from './diagram'
import LinkOptions from './LinkOptions.vue'
import { SYMBOLS, drawItem, elementOf, partsOf, readItem, sizeOf, symbolOf, type Item, type Part } from './symbols'
import { confirm } from '../dialogs'

// The drawing board: places symbols, pipes and words on a diagram and says
// which stream moves each part. It works on the diagram's own SVG, so a
// picture made elsewhere stays underneath as the background.
const props = defineProps<{ svg: string; bindings: Binding[]; clicks: Click[]; pages: DashboardPage[]; variables: DashboardVariable[]; deviceId: string }>()
const emit = defineEmits<{ save: [o: { svg: string; bindings: Binding[]; clicks: Click[] }]; cancel: [] }>()
const reader = useReader()

interface Drawing {
  items: Item[]
  bindings: Binding[]
  clicks: Click[]
}
const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v))
const view = ref([0, 0, 800, 480]) // x, y, width, height
const background = ref('') // what was not placed here, already cleaned
const baseIds = new Set<string>()
const now = ref<Drawing>({ items: [], bindings: clone(props.bindings), clicks: clone(props.clicks) })
const problem = ref('')
let rootAttrs = ''

function open() {
  if (!props.svg) return
  try {
    const { svg } = sanitizeSvg(props.svg)
    const box = (svg.getAttribute('viewBox') ?? '').split(/[\s,]+/).map(Number)
    if (box.length === 4 && box.every(Number.isFinite) && box[2]! > 0 && box[3]! > 0) view.value = box
    const out = new XMLSerializer()
    let rest = ''
    for (const child of Array.from(svg.childNodes)) {
      const item = child instanceof Element ? readItem(child) : null
      if (item) now.value.items.push(item)
      else rest += out.serializeToString(child)
    }
    // Colours and fonts set on the root apply to everything inside it.
    const keep = Array.from(svg.attributes).filter((a) => !['width', 'height', 'viewBox', 'xmlns', 'id', 'class'].includes(a.name) && !a.name.startsWith('xmlns:'))
    rootAttrs = keep.map((a) => ` ${a.name}="${a.value.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;')}"`).join('')
    background.value = rest.trim() && rootAttrs ? `<g${rootAttrs}>${rest}</g>` : rest
    svg.querySelectorAll('[id]').forEach((e) => baseIds.add(e.id))
  } catch (e) {
    problem.value = (e as Error).message
  }
}
open()
const unit = computed(() => Math.max(view.value[2]! / 800, 0.01)) // the size of things on small or large pictures
const GRID = computed(() => 10 * unit.value)
const snap = (v: number) => Math.round(v / GRID.value) * GRID.value

// ---- Undo ----
const past = ref<string[]>([])
const future = ref<string[]>([])
const mark = () => {
  const s = JSON.stringify(now.value)
  if (past.value[past.value.length - 1] !== s) past.value = [...past.value.slice(-99), s]
  future.value = []
}
function step(back: boolean) {
  const [from, to] = back ? [past.value, future.value] : [future.value, past.value]
  const s = from.pop()
  if (!s) return
  to.push(JSON.stringify(now.value))
  now.value = JSON.parse(s)
  picked.value = now.value.items.some((i) => i.id === picked.value) ? picked.value : ''
}

// ---- Placing ----
const picked = ref('')
const item = computed(() => now.value.items.find((i) => i.id === picked.value))
const search = ref('')
const groups = computed(() => {
  const q = search.value.trim().toLowerCase()
  const out = new Map<string, typeof SYMBOLS>()
  for (const s of SYMBOLS) if (!q || `${s.name} ${s.group}`.toLowerCase().includes(q)) out.set(s.group, [...(out.get(s.group) ?? []), s])
  return [...out]
})
const thumb = (id: string) => drawItem({ id: `lib-${id}`, kind: id, x: 0, y: 0, scale: 1, turn: 0 })
function freeId(kind: string) {
  for (let k = 1; ; k++) {
    const id = `${kind}${k}`
    if (!baseIds.has(id) && !now.value.items.some((i) => i.id === id)) return id
  }
}
function add(kind: string, at?: { x: number; y: number }) {
  mark()
  const i: Item = { id: freeId(kind), kind, x: 0, y: 0, scale: unit.value, turn: 0, ...(kind === 'label' ? { text: 'Text' } : {}) }
  const box = sizeOf(i)
  const [vx, vy, vw, vh] = view.value as [number, number, number, number]
  // Without a place: the middle, a little further for each one there.
  const shift = (now.value.items.length % 8) * 2 * GRID.value
  i.x = snap(at ? at.x - box.w / 2 : vx + vw / 2 - box.w / 2 + shift)
  i.y = snap(at ? at.y - box.h / 2 : vy + vh / 2 - box.h / 2 + shift)
  now.value.items.push(i)
  picked.value = i.id
}
const mine = (i: Item) => (element: string) => element === i.id || element.startsWith(`${i.id}-`)
function remove() {
  const i = item.value
  if (!i) return
  mark()
  const own = mine(i)
  now.value.items = now.value.items.filter((x) => x !== i)
  now.value.bindings = now.value.bindings.filter((b) => !own(b.element))
  now.value.clicks = now.value.clicks.filter((c) => !own(c.element))
  picked.value = ''
}
function duplicate() {
  const i = item.value
  if (!i) return
  mark()
  const copy: Item = { ...clone(i), id: freeId(i.kind), x: i.x + 2 * GRID.value, y: i.y + 2 * GRID.value }
  copy.points = i.points?.map(([x, y]) => [x + 2 * GRID.value, y + 2 * GRID.value])
  now.value.items.push(copy)
  picked.value = copy.id
}
function reorder(front: boolean) {
  const i = item.value
  if (!i) return
  mark()
  const rest = now.value.items.filter((x) => x !== i)
  now.value.items = front ? [...rest, i] : [i, ...rest]
}
function turn() {
  if (!item.value) return
  mark()
  item.value.turn = (item.value.turn + 90) % 360
}
function resize(scale: number) {
  if (item.value && scale > 0) item.value.scale = Math.round(scale * 100) / 100
}

// ---- Pointer ----
const canvas = ref<SVGSVGElement | null>(null)
function place(e: { clientX: number; clientY: number }) {
  const p = new DOMPoint(e.clientX, e.clientY).matrixTransform(canvas.value!.getScreenCTM()!.inverse())
  return { x: p.x, y: p.y }
}
type Drag = { what: 'move' | 'size' | 'point'; k: number; from: { x: number; y: number }; was: Item; moved: boolean }
let drag: Drag | null = null
const piping = ref<[number, number][] | null>(null) // points of the pipe being drawn
const cursor = ref<[number, number] | null>(null)

// Pipes run straight across or down from the point before.
function corner(p: { x: number; y: number }): [number, number] {
  const last = piping.value?.[piping.value.length - 1]
  const [x, y] = [snap(p.x), snap(p.y)]
  if (!last) return [x, y]
  return Math.abs(x - last[0]) >= Math.abs(y - last[1]) ? [x, last[1]] : [last[0], y]
}
function endPipe() {
  const pts = (piping.value ?? []).filter((p, k, all) => !k || p[0] !== all[k - 1]![0] || p[1] !== all[k - 1]![1])
  piping.value = cursor.value = null
  if (pts.length < 2) return
  mark()
  const i: Item = { id: freeId('pipe'), kind: 'pipe', x: 0, y: 0, scale: unit.value, turn: 0, points: pts }
  now.value.items.unshift(i) // pipes run behind the symbols
  picked.value = i.id
}
function down(e: PointerEvent, i?: Item, what: Drag['what'] = 'move', k = 0) {
  if (e.button !== 0) return
  if (piping.value) {
    piping.value.push(corner(place(e)))
    return
  }
  picked.value = i?.id ?? ''
  if (!i) return
  e.preventDefault()
  ;(document.activeElement as HTMLElement | null)?.blur?.()
  canvas.value!.setPointerCapture(e.pointerId)
  drag = { what, k, from: place(e), was: clone(i), moved: false }
}
function move(e: PointerEvent) {
  const p = place(e)
  if (piping.value) {
    cursor.value = corner(p)
    return
  }
  const i = item.value
  if (!drag || !i) return
  const [dx, dy] = [p.x - drag.from.x, p.y - drag.from.y]
  if (!drag.moved) {
    if (Math.hypot(dx, dy) < 3 * unit.value) return
    mark()
    drag.moved = true
  }
  const w = drag.was
  if (drag.what === 'size') {
    const box = sizeOf(w)
    resize(Math.min(20 * unit.value, Math.max(0.2 * unit.value, w.scale * Math.max((box.w + dx) / box.w, (box.h + dy) / box.h))))
  } else if (drag.what === 'point') {
    i.points = w.points!.map((q, k) => (k === drag!.k ? [snap(q[0] + dx), snap(q[1] + dy)] : q))
  } else if (w.points) {
    const [sx, sy] = [snap(dx), snap(dy)]
    i.points = w.points.map(([x, y]) => [x + sx, y + sy])
  } else {
    i.x = snap(w.x + dx)
    i.y = snap(w.y + dy)
  }
}
const up = () => (drag = null)
const startPipe = () => {
  picked.value = ''
  piping.value = []
}
function dropped(e: DragEvent) {
  const kind = e.dataTransfer?.getData('text/x-symbol')
  if (kind && (kind === 'label' || symbolOf(kind))) add(kind, place(e))
}

function key(e: KeyboardEvent) {
  const typing = (e.target as HTMLElement).closest('input, select, textarea')
  if (e.key === 'Escape') {
    if (piping.value) piping.value = cursor.value = null
    else picked.value = ''
    return
  }
  if (typing) return
  const mod = e.ctrlKey || e.metaKey
  const arrows: Record<string, [number, number]> = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }
  if (e.key === 'Enter' && piping.value) endPipe()
  else if (mod && e.key.toLowerCase() === 'z') step(!e.shiftKey)
  else if (mod && e.key.toLowerCase() === 'd') duplicate()
  else if (e.key === 'Delete' || e.key === 'Backspace') remove()
  else if (arrows[e.key] && item.value) {
    const [dx, dy] = arrows[e.key]!.map((v) => v * GRID.value) as [number, number]
    mark()
    const i = item.value
    if (i.points) i.points = i.points.map(([x, y]) => [x + dx, y + dy])
    else (i.x += dx), (i.y += dy)
  } else return
  e.preventDefault()
}

// ---- What moves the picked item ----
const streams = ref<string[]>([])
const root = ref<HTMLElement | null>(null)
const under = ref<SVGGElement | null>(null)
onMounted(async () => {
  // Placed as elements: the HTML parser must not read other people's SVG.
  if (background.value) under.value!.replaceChildren(...Array.from(sanitizeSvg(`<svg xmlns="http://www.w3.org/2000/svg">${background.value}</svg>`).svg.childNodes))
  window.addEventListener('keydown', key)
  await nextTick()
  root.value?.focus()
  if (!props.deviceId) return
  const rows = await reader.latestMany({ devices: [props.deviceId] }).catch(() => [])
  streams.value = Object.keys(rows[0]?.streams ?? {}).sort()
})
onUnmounted(() => window.removeEventListener('keydown', key))

const val = (e: Event) => (e.target as HTMLInputElement).value
const bound = (p: Part) => now.value.bindings.find((b) => b.element === elementOf(item.value!, p.part) && b.action === p.action)
function bind(p: Part, stream: string) {
  mark()
  const b = bound(p)
  if (b) {
    b.stream = stream.trim()
    if (!b.stream) now.value.bindings = now.value.bindings.filter((x) => x !== b)
  } else if (stream.trim()) {
    const { action, rules, min, max, unit: u } = p
    now.value.bindings.push(clone({ element: elementOf(item.value!, p.part), stream: stream.trim(), action, rules, min, max, unit: u }))
  }
}
const ruleError = (rules?: string) => {
  try {
    parseRules(rules)
    return ''
  } catch (e) {
    return (e as Error).message
  }
}
const click = computed(() => now.value.clicks.find((c) => c.element === picked.value))
function setClick(c?: Omit<Click, 'element'>) {
  mark()
  now.value.clicks = [...now.value.clicks.filter((x) => x.element !== picked.value), ...(c ? [{ ...c, element: picked.value }] : [])]
}
const does = computed({
  get: () => (!click.value ? '' : click.value.page ? 'page' : 'command'),
  set: (v: string) => setClick(v === 'page' ? { page: props.pages[0]!.id } : v === 'command' ? { command: '', confirm: true, ttl: '1m' } : undefined),
})
const title = (i: Item) => (i.kind === 'pipe' ? 'Pipe' : i.kind === 'label' ? 'Text' : symbolOf(i.kind)!.name)

function save() {
  const bad = now.value.clicks.find((c) => !c.page && !c.command)
  if (bad) {
    picked.value = bad.element
    problem.value = 'Give the command to send when this is clicked, or choose nothing.'
    return
  }
  if (!now.value.items.length && !background.value) {
    problem.value = 'Place something on the drawing first.'
    return
  }
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${view.value.join(' ')}">${background.value}${now.value.items.map(drawItem).join('')}</svg>`
  emit('save', { svg, bindings: clone(now.value.bindings), clicks: clone(now.value.clicks) })
}
const before = JSON.stringify([now.value, view.value])
const cancel = async () => (JSON.stringify([now.value, view.value]) === before || (await confirm('Discard this drawing?', { action: 'Discard' }))) && emit('cancel')
const setSize = (k: 2 | 3, e: Event) => {
  const v = Number(val(e))
  if (v >= 50 && v <= 10000) view.value = view.value.map((x, j) => (j === k ? v : x))
}
</script>

<template>
  <div ref="root" class="board" role="dialog" aria-modal="true" aria-label="Drawing board" tabindex="-1">
    <header class="board-head">
      <strong>Drawing board</strong>
      <button class="small secondary" :disabled="!past.length" @click="step(true)">Undo</button>
      <button class="small secondary" :disabled="!future.length" @click="step(false)">Redo</button>
      <button class="small secondary" :aria-pressed="!!piping" @click="piping ? endPipe() : startPipe()">{{ piping ? 'Finish pipe' : 'Draw a pipe' }}</button>
      <button class="small secondary" @click="add('label')">Add text</button>
      <label class="inline">Size <input type="number" class="num" aria-label="Width" :value="view[2]" @change="setSize(2, $event)" /> × <input type="number" class="num" aria-label="Height" :value="view[3]" @change="setSize(3, $event)" /></label>
      <span class="hint">{{ piping ? 'Click where the pipe starts and turns. Double-click to finish.' : problem ? '' : 'Drag a symbol onto the drawing, or click it.' }}</span>
      <span v-if="problem" class="error">{{ problem }}</span>
      <span class="board-end"><button @click="save">Use drawing</button> <button class="link" @click="cancel">Cancel</button></span>
    </header>

    <aside class="board-side">
      <input v-model="search" placeholder="Find a symbol" aria-label="Find a symbol" />
      <template v-for="[name, list] in groups" :key="name">
        <h3>{{ name }}</h3>
        <div class="board-lib">
          <button v-for="s in list" :key="s.id" type="button" draggable="true" :title="s.name" @click="add(s.id)" @dragstart="$event.dataTransfer!.setData('text/x-symbol', s.id)">
            <svg :viewBox="`-2 -2 ${s.w + 4} ${s.h + 4}`" aria-hidden="true" v-html="thumb(s.id)"></svg>
            <span>{{ s.name }}</span>
          </button>
        </div>
      </template>
      <p v-if="!groups.length" class="hint">No symbol has that name.</p>
    </aside>

    <div class="board-paper" @dragover.prevent @drop.prevent="dropped">
      <svg
        ref="canvas"
        :viewBox="view.join(' ')"
        :class="{ piping }"
        @pointerdown.self="down($event)"
        @pointermove="move"
        @pointerup="up"
        @pointercancel="up"
        @dblclick="piping && endPipe()"
      >
        <defs>
          <pattern id="board-dots" :width="GRID * 2" :height="GRID * 2" patternUnits="userSpaceOnUse"><circle :cx="GRID" :cy="GRID" :r="unit" fill="#bcccdc" /></pattern>
        </defs>
        <rect :x="view[0]" :y="view[1]" :width="view[2]" :height="view[3]" fill="var(--paper)" pointer-events="none" />
        <rect :x="view[0]" :y="view[1]" :width="view[2]" :height="view[3]" fill="url(#board-dots)" pointer-events="none" />
        <g ref="under" pointer-events="none"></g>
        <!-- drawItem escapes what people type. -->
        <g v-for="i in now.items" :key="i.id" class="board-item" @pointerdown.stop="down($event, i)" v-html="drawItem(i)"></g>
        <g v-if="item && !item.points" class="board-frame">
          <rect :x="item.x - 4 * unit" :y="item.y - 4 * unit" :width="sizeOf(item).w + 8 * unit" :height="sizeOf(item).h + 8 * unit" :stroke-width="1.5 * unit" pointer-events="none" />
          <rect class="grip" :x="item.x + sizeOf(item).w - unit" :y="item.y + sizeOf(item).h - unit" :width="10 * unit" :height="10 * unit" @pointerdown.stop="down($event, item, 'size')" />
        </g>
        <g v-else-if="item" class="board-frame">
          <circle v-for="(p, k) in item.points" :key="k" class="grip" :cx="p[0]" :cy="p[1]" :r="7 * unit" @pointerdown.stop="down($event, item, 'point', k)" />
        </g>
        <polyline
          v-if="piping"
          :points="[...piping, ...(cursor ? [cursor] : [])].map((p) => p.join(',')).join(' ')"
          fill="none" stroke="#2680c2" :stroke-width="10 * unit" opacity="0.5" stroke-linejoin="round" stroke-linecap="round" pointer-events="none"
        />
      </svg>
    </div>

    <aside class="board-side board-props">
      <p v-if="!item" class="hint">
        Pick something on the drawing to connect it to a stream, turn it or change its size. Arrow keys move it, Delete removes it.
      </p>
      <template v-else>
        <h2>{{ title(item) }}</h2>
        <label v-if="!item.points">{{ item.kind === 'label' ? 'Text' : 'Caption' }} <input :value="item.text" maxlength="100" @focus="mark" @input="item.text = val($event) || undefined" /></label>
        <div class="actions">
          <button v-if="!item.points && item.kind !== 'label'" class="small secondary" @click="turn">Turn</button>
          <button class="small secondary" @click="reorder(true)">To front</button>
          <button class="small secondary" @click="reorder(false)">To back</button>
          <button class="small secondary" @click="duplicate">Copy</button>
          <button class="small danger" @click="remove">Remove</button>
        </div>
        <label v-if="item.kind !== 'label' || !item.points">
          Size (%) <input type="number" class="num" min="20" max="2000" step="10" :value="Math.round((item.scale / unit) * 100)" @change="mark(), resize((Number(val($event)) / 100) * unit)" />
        </label>

        <h3 v-if="partsOf(item).length">Live values</h3>
        <datalist id="board-streams"><option v-for="s in streams" :key="s" :value="s" /></datalist>
        <div v-for="p in partsOf(item)" :key="item.id + p.part + p.action" class="board-part">
          <label>{{ p.name }} <input list="board-streams" placeholder="stream" :value="bound(p)?.stream" @change="bind(p, val($event))" /></label>
          <template v-if="bound(p)">
            <div v-if="p.action === 'level'" class="row">
              <label>Empty at <input v-model.number="bound(p)!.min" type="number" step="any" class="num" /></label>
              <label>Full at <input v-model.number="bound(p)!.max" type="number" step="any" class="num" /></label>
            </div>
            <label v-if="p.action === 'text'">Unit <input v-model="bound(p)!.unit" size="6" /></label>
            <label v-else>{{ ['fill', 'stroke', 'level'].includes(p.action) ? 'Colours' : 'When (blank: when on)' }} <input v-model="bound(p)!.rules" :placeholder="['fill', 'stroke', 'level'].includes(p.action) ? '> 80 red, default gray' : '= true'" /></label>
            <span v-if="ruleError(bound(p)!.rules)" class="error">{{ ruleError(bound(p)!.rules) }}</span>
          </template>
        </div>

        <h3>When clicked</h3>
        <select v-model="does" aria-label="When clicked">
          <option value="">Nothing</option>
          <option value="command">Send a command</option>
          <option v-if="pages.length" value="page">Open a page</option>
        </select>
        <template v-if="click?.page">
          <LinkOptions :link="{ page: click.page, set: click.set }" :pages="pages" :variables="variables" from="as picked" @change="(l) => setClick(l)" />
        </template>
        <template v-else-if="click">
          <label>Command <input v-model="click.command" placeholder="start_pump" /></label>
          <label class="check"><input v-model="click.confirm" type="checkbox" /> Ask first</label>
          <p class="hint">Parameters can be added in the tile's settings.</p>
        </template>
      </template>
    </aside>
  </div>
</template>

<style>
.board { position: fixed; inset: 0; z-index: 50; background: var(--page); display: grid; grid-template: auto 1fr / 210px 1fr 270px; outline: none; }
.board-head { grid-column: 1 / -1; display: flex; gap: 10px; align-items: center; flex-wrap: wrap; padding: 10px 16px; background: var(--surface); border-bottom: 1px solid var(--line); }
.board-head .inline { margin: 0; font-size: 13px; }
.board-head .error { width: auto; }
.board-head [aria-pressed='true'] { background: var(--accent); color: #fff; }
.board-end { margin-left: auto; display: flex; gap: 12px; align-items: center; }
.board-side { overflow: auto; padding: 12px; background: var(--surface); border-right: 1px solid var(--line); min-height: 0; }
.board-side > input { width: 100%; box-sizing: border-box; }
.board-side h3 { font-size: 13px; margin: 14px 0 6px; color: var(--text-3); }
.board-lib { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; }
.board-lib button { background: var(--surface); color: inherit; border: 1px solid var(--line); padding: 8px 4px 6px; font-size: 12px; display: flex; flex-direction: column; align-items: center; gap: 4px; cursor: grab; }
.board-lib button:hover { border-color: var(--accent); }
.board-lib svg { width: 100%; height: 48px; pointer-events: none; background: var(--paper); border-radius: 4px; }
.board-paper { padding: 16px; min-width: 0; min-height: 0; display: flex; }
.board-paper svg { width: 100%; height: 100%; touch-action: none; user-select: none; }
.board-paper svg.piping, .board-paper svg.piping .board-item { cursor: crosshair; }
.board-item { cursor: move; }
.board-frame rect { fill: none; stroke: var(--accent); }
.board-frame .grip { fill: #fff; stroke: var(--accent); cursor: nwse-resize; vector-effect: non-scaling-stroke; stroke-width: 2; }
.board-frame circle.grip { cursor: move; }
.board-props { border-left: 1px solid var(--line); border-right: 0; display: flex; flex-direction: column; gap: 10px; }
.board-props > * { flex: none; }
.board-props h2, .board-props h3 { margin: 0; }
.board-props label:not(.check) { display: flex; flex-direction: column; gap: 4px; font-size: 13px; }
.board-props input:not([type='checkbox']):not(.num) { width: 100%; box-sizing: border-box; }
.board-part { border-top: 1px solid var(--line-soft); padding-top: 8px; display: flex; flex-direction: column; gap: 6px; }
@media (max-width: 760px) {
  .board { grid-template: auto minmax(220px, 45vh) auto auto / 1fr; overflow: auto; }
  .board-paper { order: 1; }
  .board-props { order: 2; border: 0; }
  .board-side { order: 3; }
}
</style>
