<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { StateTime, Widget } from '../api'
import { useReader } from '../reader'
import { useStale } from '../stale'
import { byRange, byRules, byValue, measured, type Category, type Sorter } from './categories'
import CategoryColumns from './CategoryColumns.vue'
import { everyReading, timeCells, timeHead, type Csv } from './csv'
import { parseRules, type Rule } from './diagram'
import { lasted, percent } from './format'
import { bucketSeconds, bucketStart, type TimeWindow } from './timerange'

// How long readings were in each category: a coloured bar for each, or bars
// over time that are split by category.
const reader = useReader()
const props = defineProps<{
  widget: Widget
  deviceIds: string[]
  names: Record<string, string>
  window: TimeWindow
  timezone: string
  tick: number
  editing: boolean
}>()
const emit = defineEmits<{ zoom: [from: number, to: number]; unzoom: [] }>()

interface Group {
  key: string
  device: string
  stream: string
  label: string
  states: StateTime[]
}
const opts = computed(() => props.widget.options ?? {})
const overTime = computed(() => !!opts.value.stack)
const { after } = useStale(() => opts.value.staleAfter)
const groups = ref<Group[]>([])
const sorter = ref<Sorter>({ rules: [], list: [], of: () => ({ key: '', label: '', color: '' }) })
const shown = ref<{ w: TimeWindow; end: number; bucket: number }>({ w: props.window, end: props.window.to, bucket: 0 })
const error = ref('')
const loaded = ref(false)

let run = 0
let last = 0
async function load() {
  const mine = ++run
  last = Date.now()
  let rules: Rule[]
  try {
    rules = parseRules(opts.value.rules)
  } catch (e) {
    return void (error.value = (e as Error).message)
  }
  const tz = props.timezone
  const w = { ...props.window }
  const bucket = overTime.value ? bucketSeconds(opts.value.bucket, w.to - w.from, 40) : 0
  if (bucket) {
    // Whole bars at both ends; the last one is still filling.
    w.from = bucketStart(w.from, bucket, tz)
    w.to = Math.max(w.to, bucketStart(w.to - 1, bucket, tz) + bucket * 1000)
  }
  const wanted = props.deviceIds.slice(0, 10).flatMap((device) =>
    (props.widget.streams ?? []).map((stream) => ({
      key: `${device}/${stream}`, device, stream, label: props.deviceIds.length > 1 ? `${props.names[device] ?? device.slice(0, 8)} ${stream}` : stream,
    })),
  )
  let end = w.to
  const ask = async (sort: Sorter['rules']) => {
    const q = { from: w.from, to: w.to, bucket: bucket ? `${bucket}s` : undefined, rules: sort, hold: after.value ? `${after.value / 1000}s` : undefined, tz }
    const got = await Promise.all(
      wanted.map((g) =>
        reader.states(g.device, g.stream, q).then((r) => ((end = Date.parse(r.to)), { ...g, states: r.states })).catch(() => null),
      ),
    )
    return got.filter((g) => g !== null)
  }
  let sort = byRules(rules, opts.value.unit)
  let out = await ask(rules)
  if (!rules.length) {
    const all = out.flatMap((g) => g.states)
    sort = byValue(all)
    if (measured(all)) {
      const spread = await Promise.all(out.map((g) => reader.buckets(g.device, g.stream, { from: w.from, to: w.to, bucket: `${bucketSeconds('', w.to - w.from, 40)}s`, tz }).then((r) => r.buckets).catch(() => [])))
      const ends = spread.flat()
      if (ends.length) {
        sort = byRange(Math.min(...ends.map((b) => b.min)), Math.max(...ends.map((b) => b.max)), opts.value.unit)
        out = await ask(sort.rules)
      }
    }
  }
  if (mine !== run) return // a newer request is on its way
  groups.value = out
  sorter.value = sort
  shown.value = { w, end, bucket }
  loaded.value = true
  error.value = wanted.length && !out.length ? 'No access to this data' : ''
}
watch(
  () => JSON.stringify([props.deviceIds, props.widget.streams, props.timezone, opts.value.rules, opts.value.unit, opts.value.stack, opts.value.bucket, after.value, props.window.key]),
  load,
  { immediate: true },
)
// Long periods change slowly and take the server longer to add up.
watch(() => props.tick, () => props.window.live && Date.now() - last > (props.window.to - props.window.from) / 2000 && load())

const total = (list: { seconds: number }[]) => list.reduce((n, x) => n + x.seconds, 0)
const shownGroups = computed(() =>
  groups.value.map((g) => {
    const time = new Map<string, number>()
    for (const s of g.states) {
      const k = sorter.value.of(s).key
      time.set(k, (time.get(k) ?? 0) + s.seconds)
    }
    const known = total(g.states)
    const rows = sorter.value.list.map((c) => ({ c, seconds: time.get(c.key) ?? 0 })).filter((r) => r.seconds || r.c.key !== 'other')
    const missing = (shown.value.end - shown.value.w.from) / 1000 - known
    return { ...g, known, rows, most: Math.max(...rows.map((r) => r.seconds), 1), missing: missing > Math.max(60, known / 100) ? missing : 0 }
  }),
)
const empty = computed(() => loaded.value && groups.value.length > 0 && !shownGroups.value.some((g) => g.known))
const legend = computed<Category[]>(() => sorter.value.list.filter((c) => shownGroups.value.some((g) => g.rows.some((r) => r.c.key === c.key))))

function csv(): Csv {
  const { of } = sorter.value
  const hours = (s: number) => Math.round((s / 3600) * 10000) / 10000
  if (!overTime.value)
    return [
      ['Device', 'Stream', 'Category', 'Hours', 'Share of the time with readings (%)'],
      ...shownGroups.value.flatMap((g) => g.rows.map((r) => [props.names[g.device] ?? g.device, g.stream, r.c.label, hours(r.seconds), g.known ? Math.round((r.seconds / g.known) * 1000) / 10 : 0])),
    ]
  return [
    [...timeHead(props.timezone), 'Device', 'Stream', 'Category', 'Hours'],
    ...shownGroups.value.flatMap((g) => {
      const sum = new Map<string, { ts: string; label: string; seconds: number }>()
      for (const s of g.states) {
        const c = of(s)
        const k = `${s.ts}/${c.key}`
        sum.set(k, { ts: s.ts, label: c.label, seconds: (sum.get(k)?.seconds ?? 0) + s.seconds })
      }
      return [...sum.values()].map((x) => [...timeCells(x.ts, props.timezone), props.names[g.device] ?? g.device, g.stream, x.label, hours(x.seconds)])
    }),
  ]
}
const everything = () => everyReading(reader, props.deviceIds.slice(0, 10), props.widget.streams ?? [], props.names, shown.value.w, props.timezone)
defineExpose({ csv, everything })
</script>

<template>
  <div class="w-cats" :class="{ time: overTime }">
    <p v-if="!deviceIds.length" class="muted">No device to show. Pick one above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <p v-else-if="empty" class="muted w-none">No data in this period.</p>
    <template v-else>
      <section v-for="g in shownGroups" :key="g.key">
        <h4 v-if="shownGroups.length > 1">{{ g.label }}</h4>
        <CategoryColumns
          v-if="overTime"
          :label="`${widget.title || g.label}: time in each category`"
          :states="g.states"
          :sorter="sorter"
          :window="shown.w"
          :bucket="shown.bucket"
          :timezone="timezone"
          :editing="editing"
          @zoom="(a, b) => emit('zoom', a, b)"
          @unzoom="emit('unzoom')"
        />
        <template v-else>
          <ul class="w-cat-rows">
            <li v-for="r in g.rows" :key="r.c.key" :title="`${r.c.label}: ${lasted(r.seconds)}, ${percent(r.seconds, g.known)} of the time with readings`">
              <span class="w-cat-name">{{ r.c.label }}</span>
              <span class="w-cat-track"><i :style="{ width: `${(r.seconds / g.most) * 100}%`, background: r.c.color }"></i></span>
              <b>{{ percent(r.seconds, g.known) }}</b>
              <span class="w-cat-time">{{ lasted(r.seconds) }}</span>
            </li>
          </ul>
        </template>
        <p v-if="g.missing && !overTime" class="hint">No good readings for {{ lasted(g.missing) }} of this period.</p>
      </section>
      <div v-if="overTime" class="legend">
        <span v-for="c in legend" :key="c.key"><i :style="{ background: c.color }"></i>{{ c.label }}</span>
      </div>
    </template>
  </div>
</template>
