<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { api, type PageLink, type Point, type Widget } from '../api'
import { fmt, readingName } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { match, parseRules, sanitizeSvg, shown, type Binding, type Click } from './diagram'
import { confirm } from '../dialogs'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; name: string; timezone: string; tick: number; editing: boolean }>()
const emit = defineEmits<{ ids: [ids: string[]]; open: [link: PageLink] }>()
const box = ref<HTMLElement | null>(null)
const error = ref('')
const notice = ref('')
const values = ref<Record<string, Point>>({})
let svg: SVGSVGElement | null = null
// Original look of each bound element, to restore when no rule applies.
const original = new Map<Element, { fill: string; stroke: string; y?: number; h?: number }>()

const bindings = () => (props.widget.options?.bindings ?? []) as Binding[]
const clicks = () => (props.widget.options?.clicks ?? []) as Click[]

function build() {
  error.value = ''
  original.clear()
  if (!box.value) return
  box.value.replaceChildren()
  svg = null
  const text = props.widget.options?.svg as string | undefined
  if (!text) {
    error.value = props.editing ? 'Upload an SVG picture in the tile settings.' : 'No picture.'
    return
  }
  try {
    const out = sanitizeSvg(text)
    svg = out.svg
    emit('ids', out.ids)
  } catch (e) {
    error.value = (e as Error).message
    return
  }
  box.value.appendChild(svg)
  for (const c of clicks()) {
    const el = find(c.element)
    if (!el) continue
    el.classList.add('sm-click')
    el.addEventListener('click', () => (c.page ? !props.editing && emit('open', { page: c.page, set: c.set }) : send(c)))
  }
  paint()
}

const find = (id: string) => (svg ? svg.querySelector<SVGElement>(`[id="${CSS.escape(id)}"]`) : null)

// Shapes a colour applies to: the element, or every shape inside a group.
const shapes = (el: SVGElement) =>
  el.localName === 'g' ? Array.from(el.querySelectorAll<SVGElement>('path,rect,circle,ellipse,polygon,polyline,line,text')) : [el]

function paint() {
  if (!svg) return
  for (const b of bindings()) {
    const el = find(b.element)
    if (!el) continue
    const v = values.value[b.stream]?.value
    let rules: ReturnType<typeof parseRules> = []
    try {
      rules = parseRules(b.rules)
    } catch {
      /* shown in the editor */
    }
    switch (b.action) {
      case 'text':
        el.textContent = fmt(v, b.unit === undefined ? props.widget : { ...props.widget, options: { ...props.widget.options, unit: b.unit } })
        break
      case 'fill':
      case 'stroke': {
        const color = match(rules, v)?.color
        for (const s of shapes(el)) {
          if (!original.has(s)) original.set(s, { fill: s.style.fill, stroke: s.style.stroke })
          s.style[b.action] = color ?? original.get(s)![b.action]
        }
        break
      }
      case 'visible':
        el.style.display = shown(rules, v) ? '' : 'none'
        break
      case 'spin':
        el.classList.toggle('sm-spin', shown(rules, v))
        break
      case 'flow':
        el.classList.toggle('sm-flow', shown(rules, v))
        break
      case 'level': {
        if (!(el instanceof SVGRectElement)) break
        if (!original.has(el)) original.set(el, { fill: '', stroke: '', y: el.y.baseVal.value, h: el.height.baseVal.value })
        const o = original.get(el)!
        const min = b.min ?? 0
        const max = b.max ?? 100
        const frac = typeof v === 'number' && max > min ? Math.min(1, Math.max(0, (v - min) / (max - min))) : 0
        el.setAttribute('height', String(o.h! * frac))
        el.setAttribute('y', String(o.y! + o.h! * (1 - frac)))
        const color = match(rules, v)?.color
        if (color) el.style.fill = color
        break
      }
    }
  }
}

async function load() {
  if (!props.deviceId) return
  const streams = [...new Set(bindings().map((b) => b.stream))]
  if (!streams.length) return
  try {
    const rows = await reader.latestMany({ devices: [props.deviceId], streams })
    values.value = rows[0]?.streams ?? {}
    paint()
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function send(c: Click) {
  if (props.editing || !props.deviceId || !c.command) return
  if (c.confirm && !(await confirm(`Send ${c.command} to this device?`, { action: 'Send', danger: false }))) return
  try {
    await api.sendCommand(props.deviceId, { name: c.command, params: c.params ?? {} })
    notice.value = `Sent ${c.command}`
  } catch (e) {
    notice.value = (e as Error).message
  }
  setTimeout(() => (notice.value = ''), 4000)
}

onMounted(build)
watch(() => [props.widget.options?.svg, JSON.stringify(props.widget.options?.clicks), props.editing], build)
watch(() => JSON.stringify(props.widget.options?.bindings), () => (build(), load()))
watch(() => [props.deviceId, props.tick], load, { immediate: true })

defineExpose({
  csv: (): Csv => [
    ['Device', 'Reading', 'Value', 'Unit', ...timeHead(props.timezone)],
    ...[...new Set(bindings().map((b) => b.stream).filter(Boolean))].map((s) => [props.name, readingName(s), reading(values.value[s]?.value), props.widget.options?.unit, ...timeCells(values.value[s]?.ts, props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-diagram">
    <div ref="box" class="w-diagram-box"></div>
    <p v-if="error" class="muted">{{ error }}</p>
    <p v-else-if="!deviceId" class="muted">Pick a device above.</p>
    <span v-if="notice" class="w-diagram-note">{{ notice }}</span>
  </div>
</template>

<style>
.w-diagram { position: relative; width: 100%; height: 100%; }
.w-diagram-box { width: 100%; height: 100%; }
:root[data-theme=dark] .w-diagram-box:has(svg) { background: var(--paper); border-radius: 6px; }
.w-diagram-box svg { display: block; }
.w-diagram .sm-click { cursor: pointer; }
.w-diagram .sm-click:hover { opacity: 0.8; }
.w-diagram .sm-spin { animation: sm-spin 1.2s linear infinite; transform-box: fill-box; transform-origin: center; }
.w-diagram .sm-flow { opacity: 1; animation: sm-flow 0.8s linear infinite; }
@keyframes sm-flow { to { stroke-dashoffset: -24; } }
@media (prefers-reduced-motion: reduce) { .w-diagram .sm-spin, .w-diagram .sm-flow { animation-duration: 6s; } }
@keyframes sm-spin { to { transform: rotate(360deg); } }
.w-diagram-note { position: absolute; bottom: 4px; right: 8px; font-size: 12px; background: var(--toast); color: #fff; padding: 2px 8px; border-radius: 8px; }
</style>
