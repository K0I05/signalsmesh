<script setup lang="ts">
import { ref, watch } from 'vue'
import { type Point, type Widget } from '../api'
import { ago, fmt, namedIn } from './format'
import { reading, timeCells, timeHead, type Csv } from './csv'
import { doubt, doubtful, MARK } from '../quality'
import { useReader } from '../reader'
import { useStale } from '../stale'

const reader = useReader()
const props = defineProps<{ widget: Widget; deviceId: string; name: string; timezone: string; tick: number }>()
const old = useStale(() => props.widget.options?.staleAfter)
const values = ref<Record<string, Point>>({})
const error = ref('')

async function load() {
  error.value = ''
  if (!props.deviceId) return
  try {
    const rows = await reader.latestMany({ devices: [props.deviceId], streams: props.widget.streams })
    values.value = rows[0]?.streams ?? {}
    if (!rows.length) error.value = 'No access to this device'
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.deviceId, props.tick, props.widget.streams?.join()], load, { immediate: true })

defineExpose({
  csv: (): Csv => [
    ['Device', 'Reading', 'Value', 'Unit', ...timeHead(props.timezone)],
    ...(props.widget.streams ?? []).map((s) => [props.name, namedIn(props.widget, s), reading(values.value[s]?.value), props.widget.options?.unit, ...timeCells(values.value[s]?.ts, props.timezone)]),
  ],
})
</script>

<template>
  <div class="w-values">
    <p v-if="!deviceId" class="muted">Pick a device above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <div v-for="s in widget.streams" v-else :key="s" class="w-value" :class="{ old: old(s, values[s]?.ts), bad: values[s]?.mark === 'bad' }">
      <div class="w-big">{{ fmt(values[s]?.value, widget) }}</div>
      <div class="hint"><b v-if="doubt(values[s])" class="doubt" :title="doubtful(values[s])">{{ MARK[doubt(values[s])!] }} · </b>{{ namedIn(widget, s) }} · <b v-if="old(s, values[s]?.ts)">Old · </b>{{ ago(values[s]?.ts) || 'no data' }}</div>
    </div>
  </div>
</template>
