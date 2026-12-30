<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import type { ReplayLine } from '../api'
import { browserZone, fmtTime, timeTicks } from '../widgets/timerange'

// The time that is replayed, with a bar for each alarm and incident. A click
// or a drag goes to that moment.
const props = defineProps<{ from: number; to: number; at: number; line?: ReplayLine; step: number }>()
const emit = defineEmits<{ seek: [t: number] }>()

const box = ref<HTMLElement | null>(null)
const width = ref(800)
let watcher: ResizeObserver | null = null
onMounted(() => {
  watcher = new ResizeObserver(([e]) => (width.value = Math.max(100, e!.contentRect.width)))
  watcher.observe(box.value!)
})
onUnmounted(() => watcher?.disconnect())

const x = (t: number) => ((Math.max(props.from, Math.min(props.to, t)) - props.from) / (props.to - props.from)) * width.value
const LANES = 10
const RANK = ['critical', 'major', 'minor', 'warning', 'info']
interface Bar { id: string; kind: string; left: number; width: number; lane: number; title: string }
// The worst come first, so what finds no room is the least severe.
const bars = computed(() => {
  const free: [number, number][][] = Array.from({ length: LANES }, () => [])
  const out: Bar[] = []
  let left = 0
  const put = (id: string, kind: string, from: string, to: string | undefined, title: string) => {
    const a = x(Date.parse(from))
    const b = Math.max(a + 4, x(to ? Date.parse(to) : props.to))
    const lane = free.findIndex((l) => l.every(([s, e]) => b + 1 < s || a > e + 1))
    if (lane < 0) return void left++
    free[lane]!.push([a, b])
    out.push({ id, kind, left: a, width: b - a, lane, title })
  }
  for (const i of props.line?.incidents ?? []) put(i.id, 'incident', i.openedAt, i.closedAt, `Incident: ${i.title}`)
  for (const a of [...(props.line?.alarms ?? [])].sort((a, b) => RANK.indexOf(a.severity) - RANK.indexOf(b.severity))) put(a.id, a.severity, a.raisedAt, a.clearedAt, `${a.rule}, ${a.name}`)
  return { out, left, lanes: Math.max(1, free.filter((l) => l.length).length) }
})
const pitch = computed(() => (bars.value.lanes > 5 ? 7 : 9))
const zone = browserZone()
const marks = computed(() => timeTicks({ key: '', from: props.from, to: props.to, live: false }, zone, Math.max(2, Math.floor(width.value / 85))))
const spoken = computed(() => fmtTime(props.at, zone, { weekday: 'long', month: 'long', day: 'numeric', hour: '2-digit', minute: '2-digit' }))

// ---- going to a moment ----
let held = false
const hover = ref<number | null>(null)
const timeOf = (e: PointerEvent) => {
  const r = box.value!.getBoundingClientRect()
  return props.from + Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * (props.to - props.from)
}
function down(e: PointerEvent) {
  if (e.button) return
  held = true
  box.value!.setPointerCapture(e.pointerId)
  emit('seek', timeOf(e))
}
function move(e: PointerEvent) {
  hover.value = timeOf(e)
  if (held) emit('seek', hover.value)
}
function key(e: KeyboardEvent) {
  const by: Record<string, number> = { ArrowRight: props.step, ArrowUp: props.step, ArrowLeft: -props.step, ArrowDown: -props.step, PageUp: 10 * props.step, PageDown: -10 * props.step }
  const t = e.key === 'Home' ? props.from : e.key === 'End' ? props.to : by[e.key] ? props.at + by[e.key]! : null
  if (t === null) return
  e.preventDefault()
  emit('seek', Math.max(props.from, Math.min(props.to, t)))
}
</script>

<template>
  <div class="replay-line">
    <div
      ref="box" class="replay-track" role="slider" tabindex="0" aria-label="Moment shown" :aria-valuemin="from" :aria-valuemax="to" :aria-valuenow="Math.round(at)" :aria-valuetext="spoken"
      :style="{ height: `${bars.lanes * pitch + 15}px` }" @pointerdown="down" @pointermove="move" @pointerup="held = false" @pointercancel="held = false" @pointerleave="hover = null" @keydown="key"
    >
      <span class="replay-past" :style="{ width: `${x(at)}px` }"></span>
      <i v-for="m in marks" :key="m.t" class="replay-tick" :style="{ left: `${x(m.t)}px` }"></i>
      <span v-for="b in bars.out" :key="b.kind + b.id" class="replay-bar" :class="b.kind" :title="b.title" :style="{ left: `${b.left}px`, width: `${b.width}px`, top: `${b.lane * pitch + 7}px` }"></span>
      <span v-if="hover !== null" class="replay-hover" :style="{ left: `${x(hover)}px` }"><small :class="{ left: x(hover) > width / 2 }">{{ fmtTime(hover, zone, { hour: '2-digit', minute: '2-digit' }) }}</small></span>
      <span class="replay-head" :style="{ left: `${x(at)}px` }"></span>
    </div>
    <div class="replay-times" aria-hidden="true"><span v-for="m in marks.filter((m) => x(m.t) > 12 && x(m.t) < width - 12)" :key="m.t" :style="{ left: `${x(m.t)}px` }">{{ m.label }}</span></div>
    <p v-if="line?.more || bars.left" class="hint">There were more alarms than fit here. The most severe are shown.</p>
  </div>
</template>
