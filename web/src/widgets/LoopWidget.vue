<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Control, Loop, Point, Widget } from '../api'
import { isOn } from '../command'
import { doubt, doubtful, MARK } from '../quality'
import { useReader } from '../reader'
import { useStale } from '../stale'
import ChartWidget from './ChartWidget.vue'
import ControlWidget from './ControlWidget.vue'
import { ago, colorOf, fmt, toNumber } from './format'
import type { TimeWindow } from './timerange'

// One control loop of a controller: what it measures, what it aims at and
// what it does about it, with a trend. The controller runs the loop; people
// can change the setpoint, and take over the output in manual.
const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; name: string; window: TimeWindow; timezone: string; tick: number; editing: boolean; shared: boolean }>()
const emit = defineEmits<{ zoom: [from: number, to: number]; unzoom: [] }>()
const loop = computed<Loop>(() => props.widget.options?.loop ?? { value: '', setpoint: '' })
const old = useStale(() => props.widget.options?.staleAfter)
const values = ref<Record<string, Point>>({})
const error = ref('')
const streams = computed(() => [loop.value.value, loop.value.setpoint, loop.value.output, loop.value.auto, loop.value.manual].filter((s): s is string => !!s))
let run = 0
async function load() {
  const mine = ++run
  if (!props.deviceId || !streams.value.length) return void (values.value = {})
  try {
    const rows = await reader.latestMany({ devices: [props.deviceId], streams: streams.value })
    if (mine !== run) return
    values.value = rows[0]?.streams ?? {}
    error.value = rows.length ? '' : 'No access to this device'
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => props.deviceId, () => (values.value = {}))
watch(() => [props.deviceId, props.tick, streams.value.join()], load, { immediate: true })

const lo = computed(() => loop.value.min ?? 0)
const hi = computed(() => Math.max(loop.value.max ?? 100, lo.value + 1e-9))
const outLo = computed(() => loop.value.outputMin ?? 0)
const outHi = computed(() => Math.max(loop.value.outputMax ?? 100, outLo.value + 1e-9))
function read(stream: string | undefined, a: number, b: number, unit?: string) {
  const p = stream ? values.value[stream] : undefined
  const n = toNumber(p?.value)
  const aged = n !== null && old(stream!, p?.ts)
  const m = doubt(p)
  return {
    n,
    frac: n === null ? 0 : Math.min(1, Math.max(0, (n - a) / (b - a))),
    text: n === null ? '–' : fmt(n, { ...props.widget, options: { unit, decimals: props.widget.options?.decimals ?? 1 } }),
    off: n === null || aged || m === 'bad',
    word: [m && MARK[m], aged && `old, ${ago(p?.ts)}`].filter(Boolean).join(', '),
    title: doubtful(p) || undefined,
  }
}
const unit = computed(() => props.widget.options?.unit)
const pv = computed(() => read(loop.value.value, lo.value, hi.value, unit.value))
const sp = computed(() => read(loop.value.setpoint, lo.value, hi.value, unit.value))
const out = computed(() => read(loop.value.output, outLo.value, outHi.value, loop.value.outputUnit ?? '%'))
const off = computed(() => {
  if (pv.value.n === null || sp.value.n === null || pv.value.off || sp.value.off) return ''
  const d = pv.value.n - sp.value.n
  const by = fmt(Math.abs(d), { ...props.widget, options: { unit: unit.value, decimals: props.widget.options?.decimals ?? 1 } })
  return `${by} ${d < 0 ? 'below' : 'above'} the setpoint`
})
// Automatic, manual, or not known: never said, or too long ago.
const automatic = computed<boolean | undefined>(() => {
  const s = loop.value.auto || loop.value.manual
  const p = s ? values.value[s] : undefined
  if (!p || old(s!, p.ts)) return undefined
  return isOn(p.value) === !!loop.value.auto
})
const mode = computed(() => (automatic.value === undefined ? (loop.value.auto || loop.value.manual ? 'Mode unknown' : '') : automatic.value ? 'Automatic' : 'Manual'))

// The controls are those of a control tile, so that tags, interlocks, asking
// first and the check afterwards work the same.
const controls = computed<Widget>(() => {
  const l = loop.value
  const common = { target: 'command' as const, name: 'write', confirm: true, reason: l.reason, ttl: '1m' }
  const list: Control[] = []
  const change = l.change ?? []
  if (change.includes('mode') && (l.auto || l.manual)) {
    const s = (l.auto || l.manual)!
    list.push({ ...common, label: l.auto ? 'Automatic' : 'Manual', kind: 'switch', params: { stream: s }, stream: s })
  }
  if (change.includes('setpoint') && l.setpoint) {
    list.push({ ...common, label: 'Setpoint', kind: 'number', params: { stream: l.setpoint }, stream: l.setpoint, min: lo.value, max: hi.value, unit: unit.value })
  }
  if (change.includes('output') && l.output && automatic.value === false) {
    list.push({ ...common, label: 'Output', kind: 'number', params: { stream: l.output }, stream: l.output, min: outLo.value, max: outHi.value, unit: l.outputUnit ?? '%' })
  }
  return { ...props.widget, options: { staleAfter: props.widget.options?.staleAfter, controls: list } }
})
const trend = computed<Widget>(() => {
  const l = loop.value
  return {
    ...props.widget,
    type: 'chart',
    streams: [l.value, l.setpoint, l.output].filter((s): s is string => !!s),
    options: { unit: unit.value, right: l.output ? [l.output] : [], rightUnit: l.outputUnit ?? '%' },
  }
})
// The colours of the lines in the trend.
const [PV, SP, OUT] = [colorOf(0), colorOf(1), colorOf(2)]
const roomy = computed(() => props.widget.h >= 4)
</script>

<template>
  <p v-if="!deviceId" class="muted">Pick a device above.</p>
  <p v-else-if="!loop.value || !loop.setpoint" class="muted">Name the streams of the loop in the tile's settings.</p>
  <div v-else class="w-loop">
    <div class="loop-in" :class="{ roomy }">
      <div class="loop-face">
        <div class="loop-read">
          <p v-if="error" class="muted">{{ error }}</p>
          <dl class="loop-now">
            <div class="pv" :class="{ off: pv.off }" :title="pv.title"><dt>Measured</dt><dd>{{ pv.text }}</dd><small v-if="pv.word">{{ pv.word }}</small></div>
            <div class="sp" :class="{ off: sp.off }" :title="sp.title"><dt>Setpoint</dt><dd>{{ sp.text }}</dd><small v-if="sp.word">{{ sp.word }}</small></div>
            <div v-if="loop.output" class="op" :class="{ off: out.off }" :title="out.title"><dt>Output</dt><dd>{{ out.text }}</dd><small v-if="out.word">{{ out.word }}</small></div>
          </dl>
          <div class="loop-bars" aria-hidden="true">
            <div class="loop-bar" :class="{ off: pv.off }"><i class="pv" :style="{ width: `${pv.frac * 100}%` }"></i><b v-if="sp.n !== null" :style="{ left: `${sp.frac * 100}%` }"></b></div>
            <div v-if="loop.output" class="loop-bar thin" :class="{ off: out.off }"><i class="op" :style="{ width: `${out.frac * 100}%` }"></i></div>
          </div>
          <p v-if="mode || off" class="loop-mode">
            <span v-if="mode" class="pill" :class="automatic === undefined ? '' : automatic ? 'mark-good' : 'mark-suspect'">{{ mode }}</span>
            <small v-if="off">{{ off }}</small>
          </p>
        </div>
        <ControlWidget v-if="!shared && controls.options!.controls!.length" :widget="controls" :device-id="deviceId" :name="name" :tick="tick" :editing="editing" />
      </div>
      <div v-if="roomy" class="loop-trend">
        <ChartWidget :widget="trend" :device-ids="[deviceId]" :names="{ [deviceId]: name }" :window="window" :timezone="timezone" :tick="tick" :editing="editing" @zoom="(a, b) => emit('zoom', a, b)" @unzoom="emit('unzoom')" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.w-loop { height: 100%; container-type: size; }
.loop-in { display: flex; flex-direction: column; gap: 14px; height: 100%; overflow-y: auto; }
.loop-face { flex: none; display: flex; flex-wrap: wrap; gap: 12px 32px; }
.loop-read, .loop-face > .w-controls { flex: 1 1 240px; min-width: 0; min-height: 0; }
.loop-read { display: grid; gap: 10px; align-content: start; }
.loop-trend { flex: 1 0 200px; min-width: 0; }
@container (min-width: 560px) {
  .roomy { flex-direction: row; overflow: hidden; gap: 20px; }
  .roomy .loop-face { flex: 0 0 280px; flex-direction: column; flex-wrap: nowrap; overflow-y: auto; }
  .roomy .loop-read, .roomy .loop-face > .w-controls { flex: none; }
  .roomy .loop-trend { flex: 1 1 0; }
}
.loop-now { display: grid; grid-template-columns: repeat(3, auto); justify-content: space-between; gap: 6px 14px; margin: 0; }
.loop-now dt { font-size: 13px; line-height: 18px; color: var(--muted); white-space: nowrap; }
.loop-now dt::before { content: ''; display: inline-block; width: 8px; height: 8px; border-radius: 2px; margin-right: 6px; }
.pv dt::before { background: v-bind(PV); }
.sp dt::before { background: v-bind(SP); }
.op dt::before { background: v-bind(OUT); }
.loop-now dd { margin: 0; font-size: 19px; line-height: 28px; font-weight: 600; white-space: nowrap; }
.loop-now small, .loop-mode small { color: var(--muted); }
.loop-now .off dd { color: var(--off); }
.loop-bars { display: grid; gap: 6px; }
.loop-bar { position: relative; height: 14px; border-radius: 4px; background: var(--neutral); }
.loop-bar.thin { height: 8px; }
.loop-bar i { position: absolute; inset: 0 auto 0 0; border-radius: 4px; background: var(--off); }
.loop-bar:not(.off) i.pv { background: v-bind(PV); }
.loop-bar:not(.off) i.op { background: v-bind(OUT); }
.loop-bar b { position: absolute; top: -3px; bottom: -3px; width: 3px; margin-left: -1px; background: v-bind(SP); border-radius: 2px; }
.loop-mode { display: flex; align-items: center; gap: 10px; margin: 0; }
.loop-mode .pill { margin: 0; }
</style>
