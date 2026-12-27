<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api, type Dashboard, type Device, type Widget } from '../api'
import { regained } from '../connection'
import { debounce, useLive } from '../live'
import { matches } from '../reader'
import { provideStaleAfter } from '../stale'
import { labelsFor, usedVariables, valuesOf } from '../widgets/pickers'
import { browserZone, resolveRange } from '../widgets/timerange'
import MapWidget from '../widgets/MapWidget.vue'
import AssetPanel from './AssetPanel.vue'
import DevicePanel from './DevicePanel.vue'

// One map tile of a dashboard, on its own, with the pickers it needs.
const props = defineProps<{ board: Dashboard; widget: Widget; devices: Device[] }>()

const tick = ref(0)
const error = ref('')
const zone = computed(() => props.board.spec.timezone || browserZone())
const timeWindow = computed(() => (void tick.value, resolveRange(props.board.spec.range || '24h', zone.value)))
provideStaleAfter(computed(() => props.board.spec.staleAfter))

// ---- Pickers ----
const all = computed(() => props.board.spec.variables ?? [])
const vars = computed(() => {
  const used = usedVariables([props.widget.source], all.value)
  return all.value.filter((v) => used.has(v.name))
})
const picks = reactive<Record<string, string>>({})
// Every picker offers what fits the picks before it.
const options = computed(() => {
  const out: Record<string, { id: string; name: string }[]> = {}
  for (const v of vars.value) {
    const labels = labelsFor(v.labels, all.value, picks)
    const list = labels ? props.devices.filter((d) => matches(d.labels, labels)) : []
    out[v.name] = v.by ? valuesOf(list, v.by) : list
  }
  return out
})
watch(
  options,
  (offers) => {
    for (const v of vars.value) if (!offers[v.name]!.some((o) => o.id === picks[v.name])) picks[v.name] = offers[v.name]![0]?.id ?? ''
  },
  { immediate: true },
)
const pickable = computed(() => vars.value.every((v) => picks[v.name]))

// ---- What the map shows ----
const shown = computed<Widget>(() => {
  const labels = props.widget.source.labels
  return labels ? { ...props.widget, source: { labels: labelsFor(labels, all.value, picks) ?? {} } } : props.widget
})
const deviceId = computed(() => props.widget.source.deviceId ?? picks[props.widget.source.variable ?? ''] ?? '')
const assets = ref<Device[]>([])
const followed = computed(() => {
  const labels = shown.value.source.labels
  if (!labels) return deviceId.value ? [deviceId.value] : []
  if (!Object.keys(labels).length) return []
  return [...props.devices, ...assets.value].filter((d) => matches(d.labels, labels)).map((d) => d.id)
})
const refresh = debounce(() => tick.value++, 800)
useLive(followed, refresh, refresh)
watch(regained, () => tick.value++)
// Once a minute as well, in case live updates are off.
const timer = setInterval(() => !document.hidden && tick.value++, 60000)
onUnmounted(() => clearInterval(timer))
onMounted(async () => {
  if (props.widget.options?.assets) assets.value = await api.assets().catch(() => [])
})

// The dashboard, as picked here.
const link = computed(() => ({
  path: `/dashboards/${props.board.id}`,
  query: { ...(props.widget.page ? { page: props.widget.page } : {}), ...Object.fromEntries(vars.value.map((v) => [`v.${v.name}`, picks[v.name]])) },
}))

const opened = ref<Device | null>(null)
async function open(id: string) {
  error.value = ''
  try {
    opened.value = await api.getResource(id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <section class="overview-map">
    <div class="section-head">
      <slot />
      <select v-for="v in vars" v-show="options[v.name]!.length > 1" :key="v.name" v-model="picks[v.name]" :aria-label="v.title || v.name" :title="v.title || v.name">
        <option v-for="o in options[v.name]" :key="o.id" :value="o.id">{{ o.name }}</option>
      </select>
      <span class="gap"></span>
      <slot name="actions" />
      <RouterLink :to="link">Open the dashboard</RouterLink>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <div v-if="pickable" class="card overview-map-box">
      <MapWidget :workspace="board.ownerWorkspace" :widget="shown" :device-id="deviceId" :window="timeWindow" :timezone="zone" :tick="tick" @pick="(r) => open(r.id)" />
    </div>
    <p v-else class="card pad empty">No devices for this map yet.</p>
    <AssetPanel v-if="opened?.kind === 'asset'" :key="opened.id" :asset="opened" @close="opened = null" @changed="tick++" />
    <DevicePanel v-else-if="opened" :key="opened.id" :device="opened" @close="opened = null" @changed="tick++" />
  </section>
</template>
