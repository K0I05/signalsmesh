<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import MakeMenu from './MakeMenu.vue'
import { CARD, canMake, inY, portY, reaches, streamName, type FlowMap, type Made, type MapNode, type Use } from './graph'

// Draws the flow map. A stream's dot can be dragged to a card, to make it
// read the stream, or to an empty place, to make something new from it.
const props = defineProps<{ map: FlowMap; picked: string; canEdit: boolean; search: string }>()
const emit = defineEmits<{
  pick: [key: string]
  start: [from: Use, kind: Made]
  connect: [from: Use, to: MapNode]
  refuse: [why: string]
}>()

const zoom = ref(1)
const box = ref<HTMLElement | null>(null)
const board = ref<HTMLElement | null>(null)
const setZoom = (z: number) => (zoom.value = Math.round(Math.min(1.5, Math.max(0.3, z)) * 100) / 100)
function fit() {
  const b = box.value
  if (b && props.map.width) setZoom(Math.min(1, b.clientWidth / props.map.width, Math.max(0.5, b.clientHeight / props.map.height)))
}
let fitted = false
watch(
  () => props.map.nodes.length,
  async (n) => {
    if (fitted || !n) return
    fitted = true
    await nextTick()
    fit()
  },
  { immediate: true, flush: 'post' },
)
function wheel(e: WheelEvent) {
  if (!e.ctrlKey && !e.metaKey) return // plain scrolling scrolls
  e.preventDefault()
  setZoom(zoom.value * (e.deltaY < 0 ? 1.1 : 0.9))
}

// ---- What stands out ----
const building = computed(() => props.map.nodes.find((n) => n.draft && n.key === props.picked))
const lit = computed(() => {
  const q = props.search.trim().toLowerCase()
  const text = (n: MapNode) => `${n.title} ${n.detail} ${n.outs.map((o) => streamName(o.stream)).join(' ')}`.toLowerCase()
  const seeds = q ? props.map.nodes.filter((n) => text(n).includes(q)).map((n) => n.key) : props.picked && !building.value ? [props.picked] : []
  if (!q && !seeds.length) return null
  const on = new Set(seeds)
  // Everything before and after, not the neighbours of neighbours.
  for (const [a, b] of [['from', 'to'], ['to', 'from']] as const) {
    const todo = [...seeds]
    const seen = new Set<string>()
    while (todo.length) {
      const k = todo.pop()!
      if (seen.has(k)) continue
      seen.add(k)
      on.add(k)
      for (const e of props.map.edges) if (e[a].key === k) todo.push(e[b].key)
    }
  }
  return on
})
const dim = (key: string) => !!lit.value && !lit.value.has(key)
// A search brings its first result into view.
watch(
  () => props.search,
  async () => {
    const q = props.search.trim().toLowerCase()
    const n = q && props.map.nodes.find((x) => `${x.title} ${x.detail} ${x.outs.map((o) => streamName(o.stream)).join(' ')}`.toLowerCase().includes(q))
    if (n) box.value?.scrollTo({ left: n.x * zoom.value - 60, top: n.y * zoom.value - 60, behavior: 'smooth' })
  },
)

// So does the flow being built, inside the map only.
watch(
  () => building.value && `${building.value.x},${building.value.y}`,
  async () => {
    await nextTick()
    const [n, b, z] = [building.value, box.value, zoom.value]
    if (!n || !b) return
    const [left, top] = [n.x * z, n.y * z]
    if (left < b.scrollLeft || left + CARD.w * z > b.scrollLeft + b.clientWidth || top < b.scrollTop || top + n.h * z > b.scrollTop + b.clientHeight)
      b.scrollTo({ left: left - 60, top: top - 60 })
  },
  { immediate: true },
)

// ---- Lines ----
const curve = (x1: number, y1: number, x2: number, y2: number) => {
  const d = Math.max(40, Math.abs(x2 - x1) / 2)
  return `M${x1},${y1} C${x1 + d},${y1} ${x2 - d},${y2} ${x2},${y2}`
}
const lines = computed(() =>
  props.map.edges.map((e) => ({ ...e, d: curve(e.from.x + CARD.w, portY(e.from, e.out), e.to.x, inY(e.to)), dim: dim(e.from.key) || dim(e.to.key) })),
)

// ---- Pointer ----
interface Pull {
  node: MapNode
  out: number
  x: number
  y: number
  over: string // card under the pointer
  moved: boolean
}
const pull = ref<Pull | null>(null)
let pan: { x: number; y: number; left: number; top: number } | null = null
let dragged = false // the click after a drag is not a click

function at(e: PointerEvent) {
  const r = board.value!.getBoundingClientRect()
  return { x: (e.clientX - r.left) / zoom.value, y: (e.clientY - r.top) / zoom.value }
}
function grab(e: PointerEvent, node: MapNode, out: number) {
  if (e.button !== 0 || !props.canEdit) return
  dragged = false
  ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
  pull.value = { node, out, ...at(e), over: '', moved: false }
}
function drag(e: PointerEvent) {
  const p = pull.value
  if (!p) return
  const { x, y } = at(e)
  if (!p.moved && Math.hypot(x - p.x, y - p.y) < 4) return
  const under = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-node]')?.dataset.node ?? ''
  pull.value = { ...p, x, y, moved: true, over: under }
}
function drop(e: PointerEvent) {
  const p = pull.value
  pull.value = null
  if (!p?.moved) return
  dragged = true
  const r = box.value!.getBoundingClientRect()
  if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) return
  if (!p.over) return begin(p.node, p.out, p)
  const target = props.map.nodes.find((n) => n.key === p.over)
  if (!target || target === p.node) return
  if (target.kind === 'source') return emit('refuse', 'Devices are where data starts. Drop the line on another card or on an empty place.')
  if (reaches(props.map, target.key, p.node.key)) return emit('refuse', `${p.node.title} already depends on ${target.title}, so this would go in a circle.`)
  const use = p.node.outs[p.out]!
  if (!canMake(use).includes(target.kind)) return emit('refuse', why(use, target.kind))
  emit('connect', use, target)
}
const why = (use: Use, kind: Made) =>
  streamName(use.stream) !== use.stream
    ? 'Only automations start on alarms.'
    : use.who.shared
      ? 'Devices shared by other workspaces can only feed flows.'
      : use.who.kind === 'asset' && (kind === 'flow' || kind === 'alarm')
        ? `A${kind === 'flow' ? ' flow' : 'n alarm rule'} picks devices by label, not assets. Read one asset, or use a calculation.`
        : 'This result goes to devices that are only known when it runs, so nothing can follow it here.'
const menu = ref<{ use: Use; only: Made[]; x: number; y: number } | null>(null)
watch(() => props.map, () => (menu.value = null))
function begin(node: MapNode, out: number, place = { x: node.x + CARD.w + 14, y: portY(node, out) - 10 }) {
  const use = node.outs[out]!
  const only = canMake(use)
  if (!only.length) return emit('refuse', why(use, 'flow'))
  emit('pick', '')
  const b = box.value!
  // Inside the part of the map in view.
  menu.value = {
    use, only,
    x: Math.max(8, Math.min(place.x * zoom.value - b.scrollLeft, b.clientWidth - 290)),
    y: Math.max(8, Math.min(place.y * zoom.value - b.scrollTop, b.clientHeight - 58 * only.length - 50)),
  }
}
function make(kind: Made) {
  const m = menu.value
  menu.value = null
  if (m) emit('start', m.use, kind)
}
function clickPort(node: MapNode, out: number) {
  if (dragged) dragged = false
  else begin(node, out)
}

function panStart(e: PointerEvent) {
  if (e.button !== 0 || e.pointerType !== 'mouse' || (e.target as HTMLElement).closest('[data-node]')) return
  const b = box.value!
  if (e.offsetX > b.clientWidth + b.scrollLeft && e.target === b) return // the scroll bar
  pan = { x: e.clientX, y: e.clientY, left: b.scrollLeft, top: b.scrollTop }
}
function panMove(e: PointerEvent) {
  if (!pan) return
  if (!(e.buttons & 1)) return void (pan = null)
  box.value!.scrollTo(pan.left - (e.clientX - pan.x), pan.top - (e.clientY - pan.y))
}
function panEnd(e: PointerEvent) {
  if (pan && Math.hypot(e.clientX - pan.x, e.clientY - pan.y) < 4) emit('pick', '')
  pan = null
}

const NAMES = { source: 'Devices', flow: 'Flow', calculation: 'Calculation', automation: 'Automation', alarm: 'Alarm rule' }
</script>

<template>
  <div class="flowmap card">
    <div class="flowmap-tools">
      <button type="button" class="secondary small" aria-label="Zoom out" @click="setZoom(zoom - 0.1)">−</button>
      <span class="hint">{{ Math.round(zoom * 100) }}%</span>
      <button type="button" class="secondary small" aria-label="Zoom in" @click="setZoom(zoom + 0.1)">+</button>
      <button type="button" class="secondary small" @click="fit">Fit</button>
    </div>
    <div v-if="menu" class="mapmenu" :style="{ left: `${menu.x}px`, top: `${menu.y}px` }">
      <MakeMenu :only="menu.only" @make="make" @close="menu = null" />
    </div>
    <div ref="box" class="flowmap-box" @scroll="menu = null" @wheel="wheel" @pointerdown="panStart" @pointermove="panMove" @pointerup="panEnd">
      <div :style="{ width: `${map.width * zoom}px`, height: `${map.height * zoom}px` }">
        <div ref="board" class="flowmap-board" :style="{ width: `${map.width}px`, height: `${map.height}px`, transform: `scale(${zoom})` }">
          <svg :width="map.width" :height="map.height" aria-hidden="true">
            <path v-for="l in lines" :key="l.key" :d="l.d" :class="{ dim: l.dim, draft: l.to.draft || l.from.draft, off: l.to.off || l.from.off }"><title>{{ streamName(l.stream) }}</title></path>
            <path v-if="pull?.moved" class="pull" :d="curve(pull.node.x + CARD.w, portY(pull.node, pull.out), pull.x, pull.y)" />
          </svg>
          <div
            v-for="n in map.nodes"
            :key="n.key"
            :data-node="n.key"
            class="fnode"
            :class="[n.kind, { picked: n.key === picked, dim: dim(n.key), off: n.off, draft: n.draft, target: pull?.moved && pull.over === n.key && n.kind !== 'source' }]"
            :style="{ left: `${n.x}px`, top: `${n.y}px`, width: `${CARD.w}px`, height: `${n.h}px` }"
          >
            <i v-if="n.kind !== 'source'" class="fin" />
            <button type="button" class="fhead" :style="{ height: `${CARD.head}px` }" :aria-pressed="n.key === picked" @click="emit('pick', n.key)">
              <small>{{ n.draft ? (n.id === 'draft' ? 'Not saved yet' : 'Being changed') : NAMES[n.kind] }}<b v-if="n.off && !n.draft"> · paused</b><b v-if="n.error" class="bad" :title="n.error"> · failing</b></small>
              <strong :title="n.title">{{ n.title }}</strong>
              <span v-if="n.kind !== 'source'" :title="n.detail">{{ n.detail }}</span>
            </button>
            <div v-for="(o, i) in n.outs" :key="o.stream" class="fout" :style="{ height: `${CARD.row}px` }">
              <code :title="streamName(o.stream)">{{ streamName(o.stream) }}</code>
              <button
                v-if="canEdit && !n.draft"
                type="button"
                class="fport"
                :aria-label="`Use ${streamName(o.stream)} of ${n.title}`"
                title="Click to make something from this, or drag it to a card"
                @pointerdown.stop="grab($event, n, i)"
                @pointermove="drag"
                @pointerup="drop"
                @pointercancel="pull = null"
                @click="clickPort(n, i)"
              >+</button>
              <i v-else class="fport still" />
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
