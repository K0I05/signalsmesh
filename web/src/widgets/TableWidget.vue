<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type LatestRow, type Widget } from '../api'
import { ago, fmt, readingName } from './format'

const props = defineProps<{ widget: Widget; tick: number }>()
const emit = defineEmits<{ pick: [deviceId: string] }>()
const rows = ref<LatestRow[]>([])
const error = ref('')
const sortBy = ref('')
const filter = ref('')

async function load() {
  error.value = ''
  try {
    rows.value = await api.latestMany({ labels: props.widget.source.labels, streams: props.widget.streams })
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.tick, JSON.stringify(props.widget.source), props.widget.streams?.join()], load, { immediate: true })

const streams = computed(() => props.widget.streams?.length ? props.widget.streams : [...new Set(rows.value.flatMap((r) => Object.keys(r.streams)))].sort())
const shown = computed(() => {
  const f = filter.value.toLowerCase()
  const out = rows.value.filter((r) => !f || r.device.name.toLowerCase().includes(f))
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
const lastSeen = (r: LatestRow) => {
  const ts = Object.values(r.streams).map((p) => p.ts).sort().pop()
  return ago(ts)
}
</script>

<template>
  <div class="w-table">
    <p v-if="error" class="muted">{{ error }}</p>
    <input v-if="rows.length > 8" v-model="filter" class="w-filter" placeholder="Filter by name" />
    <table>
      <thead>
        <tr>
          <th>Device</th>
          <th v-for="s in streams" :key="s" class="sortable" @click="sortBy = sortBy === s ? '' : s">{{ readingName(s) }}{{ sortBy === s ? ' ↓' : '' }}</th>
          <th>Seen</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in shown" :key="r.device.id" class="clickable" @click="emit('pick', r.device.id)">
          <td>{{ r.device.name }} <span v-if="r.access === 'shared'" class="pill shared">shared</span></td>
          <td v-for="s in streams" :key="s">{{ fmt(r.streams[s]?.value, widget) }}</td>
          <td class="hint">{{ lastSeen(r) }}</td>
        </tr>
        <tr v-if="!shown.length"><td :colspan="streams.length + 2" class="empty">No devices match.</td></tr>
      </tbody>
    </table>
  </div>
</template>
