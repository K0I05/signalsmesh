<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type Point, type Widget } from '../api'
import { ago, fmt, readingName } from './format'

const props = defineProps<{ widget: Widget; deviceId: string; tick: number }>()
const values = ref<Record<string, Point>>({})
const error = ref('')

async function load() {
  error.value = ''
  if (!props.deviceId) return
  try {
    const rows = await api.latestMany({ devices: [props.deviceId], streams: props.widget.streams })
    values.value = rows[0]?.streams ?? {}
    if (!rows.length) error.value = 'No access to this device'
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.deviceId, props.tick, props.widget.streams?.join()], load, { immediate: true })
</script>

<template>
  <div class="w-values">
    <p v-if="!deviceId" class="muted">Pick a device above.</p>
    <p v-else-if="error" class="muted">{{ error }}</p>
    <div v-for="s in widget.streams" v-else :key="s" class="w-value">
      <div class="w-big">{{ fmt(values[s]?.value, widget) }}</div>
      <div class="hint">{{ readingName(s) }} · {{ ago(values[s]?.ts) || 'no data' }}</div>
    </div>
  </div>
</template>
