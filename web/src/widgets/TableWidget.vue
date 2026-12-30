<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { type LatestRow, type LatestRows, type Point, type Widget } from '../api'
import { ago, fmt, namedIn } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { doubt, doubtful, MARK } from '../quality'
import { useReader } from '../reader'
import { useStale } from '../stale'

const reader = useReader()
const props = defineProps<{ widget: Widget; timezone: string; tick: number }>()
const emit = defineEmits<{ pick: [deviceId: string]; group: [label: string, value: string] }>()
const old = useStale(() => props.widget.options?.staleAfter)
const rows = ref<LatestRows>([])
const error = ref('')
const sortBy = ref('')
const filter = ref('')

async function load() {
  error.value = ''
  const labels = props.widget.source.labels ?? {}
  if (!Object.keys(labels).length) return void (rows.value = [])
  try {
    rows.value = await reader.latestMany({ labels, streams: props.widget.streams, assets: props.widget.options?.assets })
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.tick, JSON.stringify(props.widget.source), props.widget.streams?.join(), props.widget.options?.assets], load, { immediate: true })

const streams = computed(() => props.widget.streams?.length ? props.widget.streams : [...new Set(rows.value.flatMap((r) => Object.keys(r.streams)))].sort())

interface Line {
  key: string
  name: string
  shared: boolean
  count: number
  streams: Record<string, { value: unknown; ts?: string; all?: Point[]; mark?: Point['mark']; checks?: string[] }>
}
const newest = (ps: { ts?: string }[]) => ps.map((p) => p.ts ?? '').sort().pop() || undefined
const FNS: Record<string, (ns: number[]) => number> = {
  avg: (ns) => ns.reduce((a, b) => a + b, 0) / ns.length,
  sum: (ns) => ns.reduce((a, b) => a + b, 0),
  min: (ns) => Math.min(...ns),
  max: (ns) => Math.max(...ns),
}
// One value for a whole group: numbers combined, or how many are on.
function combine(ps: Point[]) {
  // Bad readings count nowhere, here neither.
  const nums = ps.filter((p) => p.mark !== 'bad').map((p) => p.value).filter((v): v is number => typeof v === 'number')
  const flags = ps.map((p) => p.value).filter((v) => typeof v === 'boolean')
  const value = nums.length ? FNS[props.widget.options?.fn || 'avg']!(nums) : flags.length ? `${flags.filter(Boolean).length} of ${flags.length} on` : undefined
  return { value, ts: newest(ps), all: ps }
}
const by = computed(() => props.widget.options?.groupBy ?? '')
const lines = computed<Line[]>(() => {
  if (!by.value) return rows.value.map((r) => ({ key: r.device.id, name: r.device.name, shared: r.access === 'shared', count: 1, streams: r.streams }))
  const groups = new Map<string, LatestRow[]>()
  for (const r of rows.value) {
    const g = r.device.labels[by.value]
    if (g) groups.set(g, [...(groups.get(g) ?? []), r])
  }
  return [...groups].sort(([a], [b]) => a.localeCompare(b, undefined, { numeric: true })).map(([g, rs]) => ({
    key: g, name: g, shared: false, count: rs.length,
    streams: Object.fromEntries(streams.value.map((s) => [s, combine(rs.map((r) => r.streams[s]).filter((p): p is Point => !!p))])),
  }))
})
const shown = computed(() => {
  const f = filter.value.toLowerCase()
  const out = lines.value.filter((r) => !f || r.name.toLowerCase().includes(f))
  const k = sortBy.value
  if (k) {
    out.sort((a, b) => {
      const va = a.streams[k]?.value
      const vb = b.streams[k]?.value
      if (typeof va === 'number' && typeof vb === 'number') return vb - va
      return String(va ?? '').localeCompare(String(vb ?? ''))
    })
  }
  return out
})
const seen = (r: Line) => newest(Object.values(r.streams))
// How many of the readings behind a cell are old, in words.
function aged(r: Line, s: string) {
  const c = r.streams[s]
  if (!c?.all) return old(s, c?.ts) ? `Old: from ${ago(c?.ts)}` : ''
  const n = c.all.filter((p) => old(s, p.ts)).length
  return n ? `${n} of ${c.all.length} readings are old` : ''
}
// What the quality checks say of a cell, or of how many readings behind it.
function marked(r: Line, s: string) {
  const c = r.streams[s]
  if (!c) return { word: '', title: '' }
  if (!c.all) return { word: doubt(c as Point) ? MARK[doubt(c as Point)!].toLowerCase() : '', title: doubtful(c as Point) }
  const bad = c.all.filter((p) => p.mark === 'bad').length
  return bad ? { word: `${bad} bad`, title: `${bad} of ${c.all.length} readings are bad and left out` } : { word: '', title: '' }
}
const pick = (r: Line) => (by.value ? emit('group', by.value, r.key) : emit('pick', r.key))

const first = computed(() => (props.widget.options?.assets ? 'Name' : 'Device'))

defineExpose({
  csv: (): Csv => [
    [...(by.value ? [by.value, 'Devices'] : [first.value]), ...streams.value.map((s) => namedIn(props.widget, s)), ...timeHead(props.timezone)],
    ...shown.value.map((r) => [r.name, ...(by.value ? [r.count] : []), ...streams.value.map((s) => reading(r.streams[s]?.value)), ...timeCells(seen(r), props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <input v-if="lines.length > 8" v-model="filter" class="w-filter" placeholder="Filter by name" />
    <table>
      <thead>
        <tr>
          <th>{{ by || first }}</th>
          <th v-if="by">Devices</th>
          <th v-for="s in streams" :key="s" class="sortable" @click="sortBy = sortBy === s ? '' : s">{{ namedIn(widget, s) }}{{ sortBy === s ? ' ↓' : '' }}</th>
          <th>Seen</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in shown" :key="r.key" class="clickable" tabindex="0" @click="pick(r)" @keydown.enter="pick(r)">
          <td>{{ r.name }} <span v-if="r.shared" class="pill shared">shared</span></td>
          <td v-if="by">{{ r.count }}</td>
          <td v-for="s in streams" :key="s" :class="{ old: aged(r, s) || r.streams[s]?.mark === 'bad' }" :title="[aged(r, s), marked(r, s).title].filter(Boolean).join('. ') || undefined">{{ fmt(r.streams[s]?.value, widget) }}<small v-if="aged(r, s)"> old</small><small v-if="marked(r, s).word"> {{ marked(r, s).word }}</small></td>
          <td class="hint">{{ ago(seen(r)) }}</td>
        </tr>
        <tr v-if="!shown.length"><td :colspan="streams.length + (by ? 3 : 2)" class="empty">{{ by && rows.length ? `None of these devices has the label ${by}.` : 'No devices match.' }}</td></tr>
      </tbody>
    </table>
    <p v-if="rows.more" class="hint">Only the first {{ rows.length }} devices are counted here. Narrow the labels to see the others.</p>
  </div>
</template>
