<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { type LatestRow, type Widget } from '../api'
import { match, parseRules, type Rule } from './diagram'
import { ago, fmt, readingName } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { useReader } from '../reader'
import { useStale } from '../stale'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; timezone: string; tick: number }>()
const emit = defineEmits<{ pick: [deviceId: string] }>()
const old = useStale(() => props.widget.options?.staleAfter)
const rows = ref<LatestRow[]>([])
const error = ref('')
const fleet = computed(() => !!props.widget.source.labels)
let run = 0
async function load() {
  const mine = ++run
  if (fleet.value ? !Object.keys(props.widget.source.labels!).length : !props.deviceId) return void (rows.value = [])
  try {
    const q = fleet.value ? { labels: props.widget.source.labels } : { devices: [props.deviceId] }
    const out = await reader.latestMany({ ...q, streams: props.widget.streams })
    if (mine !== run) return
    rows.value = out
    error.value = out.length ? '' : fleet.value ? 'No devices match.' : 'No access to this device'
  } catch (e) {
    if (mine === run) error.value = (e as Error).message
  }
}
watch(() => [props.deviceId, props.tick, JSON.stringify(props.widget.source), props.widget.streams?.join()], load, { immediate: true })

const rules = computed<Rule[]>(() => {
  try {
    return parseRules(props.widget.options?.rules)
  } catch {
    return []
  }
})
const lights = computed(() =>
  rows.value.flatMap((r) =>
    (props.widget.streams ?? []).map((s) => {
      const p = r.streams[s]
      const hit = p ? match(rules.value, p.value) : undefined
      const aged = old(s, p?.ts)
      const on = p?.value === true || p?.value === 1
      return {
        key: r.device.id + s,
        id: r.device.id,
        name: fleet.value ? r.device.name + ((props.widget.streams ?? []).length > 1 ? ` · ${readingName(s)}` : '') : readingName(s),
        // Without rules: green when on, grey when off or unknown.
        old: aged,
        color: aged ? 'transparent' : hit?.color ?? (!rules.value.length && on ? '#008a17' : '#9fb3c8'),
        text: p ? (hit?.label ?? fmt(p.value, props.widget)) : 'no data',
        ts: p?.ts,
        device: r.device.name,
        stream: s,
        value: p?.value,
      }
    }),
  ),
)

defineExpose({
  csv: (): Csv => [
    ['Device', 'Reading', 'State', 'Value', ...timeHead(props.timezone)],
    ...lights.value.map((l) => [l.device, readingName(l.stream), l.text, reading(l.value), ...timeCells(l.ts, props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-lights">
    <p v-if="!fleet && !deviceId" class="muted">Pick a device above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <component :is="fleet ? 'button' : 'div'" v-for="l in lights" v-else :key="l.key" class="w-light" :class="{ old: l.old }" :title="ago(l.ts)" @click="fleet && emit('pick', l.id)">
      <i :style="{ background: l.color }" aria-hidden="true"></i>
      <span><b>{{ l.text }}</b><small>{{ l.name }}</small><small v-if="l.old"><b>Old · </b>{{ ago(l.ts) }}</small></span>
    </component>
  </div>
</template>
