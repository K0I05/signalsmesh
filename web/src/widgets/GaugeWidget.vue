<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { type Point, type Widget } from '../api'
import { match, parseRules } from './diagram'
import { ago, fmt, fmtAxis, readingName, toNumber } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { doubt, doubtful, MARK } from '../quality'
import { useReader } from '../reader'
import { useStale } from '../stale'
import WindDial from './WindDial.vue'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; name: string; timezone: string; tick: number }>()
const old = useStale(() => props.widget.options?.staleAfter)
const values = ref<Record<string, Point>>({})
const error = ref('')
let run = 0
async function load() {
  const mine = ++run
  if (!props.deviceId) return
  try {
    const rows = await reader.latestMany({ devices: [props.deviceId], streams: props.widget.streams })
    if (mine !== run) return
    values.value = rows[0]?.streams ?? {}
    error.value = rows.length ? '' : 'No access to this device'
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.deviceId, props.tick, props.widget.streams?.join()], load, { immediate: true })

const min = computed(() => props.widget.options?.min ?? 0)
const max = computed(() => Math.max(props.widget.options?.max ?? 100, min.value + 1e-9))
const rules = computed(() => {
  try {
    return parseRules(props.widget.options?.rules)
  } catch {
    return []
  }
})
// The dial: 240 degrees of a circle of radius 40 around (50, 50).
const R = 40
const point = (f: number) => {
  const a = ((150 + 240 * f) * Math.PI) / 180
  return `${(50 + R * Math.cos(a)).toFixed(2)},${(50 + R * Math.sin(a)).toFixed(2)}`
}
const arc = (f: number) => `M${point(0)}A${R},${R} 0 ${240 * f > 180 ? 1 : 0} 1 ${point(f)}`
const gauges = computed(() =>
  (props.widget.streams ?? []).map((s) => {
    const n = toNumber(values.value[s]?.value)
    const aged = n !== null && old(s, values.value[s]?.ts)
    const m = doubt(values.value[s])
    const rule = n === null ? undefined : match(rules.value, n)
    return {
      s,
      n,
      frac: n === null ? 0 : Math.min(1, Math.max(0, (n - min.value) / (max.value - min.value))),
      old: aged || m === 'bad',
      doubt: doubtful(values.value[s]) || undefined,
      color: aged || m === 'bad' ? 'var(--off)' : (rule?.color ?? '#257de0'),
      word: [m && MARK[m], aged ? `Old · ${ago(values.value[s]?.ts)}` : m === 'bad' ? '' : rule?.label].filter(Boolean).join(' · '),
      text: fmt(n ?? undefined, { ...props.widget, options: { ...props.widget.options, unit: '' } }),
      ts: values.value[s]?.ts,
    }
  }),
)

defineExpose({
  csv: (): Csv => [
    ['Device', 'Reading', 'Value', 'Unit', ...timeHead(props.timezone)],
    ...(props.widget.streams ?? []).map((s) => [props.name, readingName(s), reading(values.value[s]?.value), props.widget.options?.unit, ...timeCells(values.value[s]?.ts, props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-gauges" :class="{ bars: widget.options?.style === 'bar' }">
    <p v-if="!deviceId" class="muted">Pick a device above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <WindDial v-else-if="widget.options?.style === 'wind'" :speed="gauges[0]" :direction="gauges[1]" :gust="gauges[2]" :unit="widget.options.unit" />
    <template v-for="g in gauges" v-else :key="g.s">
      <div v-if="widget.options?.style === 'bar'" class="w-gbar" :class="{ old: g.old }" :title="g.doubt">
        <div class="w-gbar-top"><span>{{ readingName(g.s) }}</span><b>{{ g.text }} {{ g.n === null ? '' : widget.options?.unit }}</b></div>
        <div class="w-gtrack" role="meter" :aria-label="readingName(g.s)" :aria-valuenow="g.n ?? undefined" :aria-valuemin="min" :aria-valuemax="max">
          <div :style="{ width: `${g.frac * 100}%`, background: g.color }"></div>
        </div>
        <div class="w-gbar-top hint"><span>{{ fmtAxis(min) }}</span><span>{{ g.word || ago(g.ts) || 'no data' }}</span><span>{{ fmtAxis(max) }}</span></div>
      </div>
      <figure v-else class="w-dial" :class="{ old: g.old }" :title="g.doubt">
        <svg viewBox="4 4 92 82" role="meter" :aria-label="readingName(g.s)" :aria-valuenow="g.n ?? undefined" :aria-valuemin="min" :aria-valuemax="max">
          <path :d="arc(1)" class="track" />
          <path v-if="g.frac > 0" :d="arc(g.frac)" :stroke="g.color" class="fill" />
          <text x="50" y="52" class="big" :textLength="g.text.length > 6 ? 56 : undefined" lengthAdjust="spacingAndGlyphs">{{ g.text }}</text>
          <text x="50" y="63" class="unit">{{ widget.options?.unit }}</text>
          <text x="15" y="83" class="end">{{ fmtAxis(min) }}</text>
          <text x="85" y="83" class="end">{{ fmtAxis(max) }}</text>
        </svg>
        <figcaption class="hint">{{ readingName(g.s) }} · {{ g.word || ago(g.ts) || 'no data' }}</figcaption>
      </figure>
    </template>
  </div>
</template>
