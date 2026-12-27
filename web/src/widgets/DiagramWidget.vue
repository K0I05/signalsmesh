<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, type DeviceControl, type PageLink, type Point, type Widget } from '../api'
import { ago, fmt, readingName } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { match, parseRules, sanitizeSvg, shown, type Binding, type Click } from './diagram'
import { answer, cautionTag, inTheWay, stopTag } from '../command'
import { confirm } from '../dialogs'
import { now, useStale } from '../stale'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; name: string; timezone: string; tick: number; editing: boolean }>()
const emit = defineEmits<{ ids: [ids: string[]]; open: [link: PageLink] }>()
const box = ref<HTMLElement | null>(null)
const error = ref('')
const notice = ref('')
const values = ref<Record<string, Point>>({})
const old = useStale(() => props.widget.options?.staleAfter)
const oldOnes = computed(() => [...new Set(bindings().map((b) => b.stream))].filter((s) => old(s, values.value[s]?.ts)))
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
  const dim = new Set<Element>()
  for (const b of bindings()) {
    const el = find(b.element)
    if (!el) continue
    const v = values.value[b.stream]?.value
    // Nothing that is only known from long ago may look as if it runs now.
    const aged = oldOnes.value.includes(b.stream)
    if (aged) dim.add(el)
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
        el.classList.toggle('sm-spin', !aged && shown(rules, v))
        break
      case 'flow':
        el.classList.toggle('sm-flow', !aged && shown(rules, v))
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
  for (const b of bindings()) {
    const el = find(b.element)
    el?.classList.toggle('sm-old', dim.has(el))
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

const newestOld = computed(() => {
  void now.value
  return ago(oldOnes.value.map((s) => values.value[s]!.ts).sort().pop())
})

// ---- clicks that send a command ----
const visitor = reader.visitor
const control = ref<DeviceControl>()
const stop = computed(() => stopTag(control.value))
async function loadControl() {
  const id = props.deviceId
  if (visitor || !id || !clicks().some((c) => c.command)) return void (control.value = undefined)
  const c = await api.control(id).catch(() => undefined)
  if (id === props.deviceId) control.value = c
}
watch(() => props.deviceId, () => (control.value = undefined))
watch(() => [props.deviceId, props.tick, JSON.stringify(props.widget.options?.clicks)], loadControl, { immediate: true })

const badNotice = ref(false)
let gone = false
let run = 0
let hide = 0
onUnmounted(() => ((gone = true), clearTimeout(hide)))
function tell(text: string, bad = false, stay = false) {
  notice.value = text
  badNotice.value = bad
  clearTimeout(hide)
  if (!stay) hide = window.setTimeout(() => (notice.value = ''), bad ? 10000 : 4000)
}
async function send(c: Click) {
  if (props.editing || visitor || !props.deviceId || !c.command) return
  const device = props.deviceId
  const why = inTheWay(control.value, c.command)
  if (why) return tell(why, true)
  const caution = cautionTag(control.value)
  const text = [c.params && Object.keys(c.params).length ? JSON.stringify(c.params) : '', caution ? `Caution: ${caution.note} (${caution.setBy})` : ''].filter(Boolean).join('. ')
  if ((c.confirm || caution) && !(await confirm(`Send ${c.command} to ${props.name || 'this device'}?`, { text: text || undefined, action: 'Send', danger: false }))) return
  if (gone || props.deviceId !== device) return
  const mine = ++run
  const alive = () => !gone && props.deviceId === device && run === mine
  try {
    const sent = await api.sendCommand(device, { name: c.command, params: c.params ?? {}, ttl: c.ttl })
    if (!(await answer(device, sent, alive, (note, bad) => alive() && tell(`${c.command}: ${note}`, bad, !bad)))) return
    await load()
    if (alive()) tell(`${c.command}: Done`)
  } catch (e) {
    if (alive()) tell((e as Error).message, true)
  }
}

onMounted(build)
watch(() => oldOnes.value.join(), paint)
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
    <p v-if="stop && !visitor" class="w-stop"><b>Do not operate</b> {{ stop.note }} <small>{{ stop.setBy }}</small></p>
    <span v-if="oldOnes.length" class="w-diagram-old" :title="oldOnes.map(readingName).join(', ')">{{ oldOnes.length === 1 ? '1 value is' : `${oldOnes.length} values are` }} old, the newest from {{ newestOld }}</span>
    <span v-if="notice" class="w-diagram-note" :class="{ bad: badNotice }" role="status">{{ notice }}</span>
  </div>
</template>

<style>
.w-diagram { position: relative; width: 100%; height: 100%; }
.w-diagram-box { width: 100%; height: 100%; }
:root[data-theme=dark] .w-diagram-box:has(svg) { background: var(--paper); border-radius: 6px; }
.w-diagram-box svg { display: block; }

.w-diagram .sm-old { opacity: 0.4; }
.w-diagram > .w-stop { position: absolute; top: 0; left: 0; right: 0; }
.w-diagram-old { position: absolute; bottom: 4px; left: 8px; font-size: 12px; background: var(--warn-bg); color: var(--warn-text); padding: 2px 8px; border-radius: 8px; }
.w-diagram-note.bad { background: var(--bad-fill); }
.w-diagram .sm-click { cursor: pointer; }
.w-diagram .sm-click:hover { opacity: 0.8; }
.w-diagram .sm-spin { animation: sm-spin 1.2s linear infinite; transform-box: fill-box; transform-origin: center; }
.w-diagram .sm-flow { opacity: 1; animation: sm-flow 0.8s linear infinite; }
@keyframes sm-flow { to { stroke-dashoffset: -24; } }
@media (prefers-reduced-motion: reduce) { .w-diagram .sm-spin, .w-diagram .sm-flow { animation-duration: 6s; } }
@keyframes sm-spin { to { transform: rotate(360deg); } }
.w-diagram-note { position: absolute; bottom: 4px; right: 8px; font-size: 12px; background: var(--toast); color: #fff; padding: 2px 8px; border-radius: 8px; }
</style>
