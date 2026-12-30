<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, formatLabels, parseLabels, type Device, type Point, type Widget } from '../api'
import { confirm, say } from '../dialogs'
import { debounce, useLive, type Change } from '../live'
import { hasRole, loadWorkspaces, nameOf } from '../workspace'
import { when } from '../composables'
import { ago, fmt, toNumber } from '../widgets/format'
import { browserZone, resolveRange } from '../widgets/timerange'
import ChartWidget from '../widgets/ChartWidget.vue'
import AlertPanel from './AlertPanel.vue'
import AttributesPanel from './AttributesPanel.vue'
import Modal from './Modal.vue'
import PositionEditor from './PositionEditor.vue'
import RadarPanel from './RadarPanel.vue'
import RelationPanel from './RelationPanel.vue'
import StretchPanel from './StretchPanel.vue'

// Everything about one asset: a site, a building, a stretch of road.
const props = defineProps<{ asset: Device; start?: Tab }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const TABS = { readings: 'Readings', relations: 'Relationships', position: 'Position', road: 'Road forecast', radar: 'Radar', alerts: 'Weather alerts', attributes: 'Attributes', settings: 'Settings' }
type Tab = keyof typeof TABS
const tab = ref<Tab>(props.start ?? 'readings')
const canEdit = computed(() => hasRole(props.asset.ownerWorkspace, 'editor'))
const tabs = computed(() => (Object.keys(TABS) as Tab[]).filter((t) => t !== 'settings' || canEdit.value))
const error = ref('')
const loading = ref(true)

async function run(fn: () => Promise<unknown>, done = '') {
  error.value = ''
  try {
    await fn()
    if (done) say(done)
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  }
}

// ---- readings ----
const latest = ref<Record<string, Point>>({})
const streams = computed(() => Object.keys(latest.value).sort())
const drawable = (s: string) => typeof latest.value[s]?.value !== 'object' && toNumber(latest.value[s]?.value) !== null
const picked = ref('')
const stream = computed(() => (picked.value && latest.value[picked.value] ? picked.value : (streams.value.find(drawable) ?? '')))
const range = ref('24h')
const zone = browserZone()
const tick = ref(0)
const bump = ref(0)
const span = computed(() => (void tick.value, resolveRange(range.value, zone)))
const chart = computed<Widget>(() => ({ id: 'asset', type: 'chart', x: 0, y: 0, w: 12, h: 4, source: {}, streams: [stream.value] }))
const show = (s: string) => fmt(latest.value[s]!.value, {} as Widget)
onMounted(async () => {
  await Promise.all([run(async () => (latest.value = await api.latest(props.asset.id))), loadWorkspaces().catch(() => {})])
  loading.value = false
})
const reload = debounce(async () => {
  latest.value = await api.latest(props.asset.id).catch(() => latest.value)
  tick.value++
}, 1000)
useLive(
  computed(() => [props.asset.id]),
  (c: Change) => (c.k === 'data' ? reload() : c.k === 'attributes' && bump.value++),
  () => {
    reload()
    bump.value++
  },
)

// ---- settings ----
const form = ref({ name: '', labels: '' })
watch(() => props.asset, (a) => (form.value = { name: a.name, labels: formatLabels(a.labels) }), { immediate: true })
const save = async () =>
  (await run(() => api.updateDevice(props.asset.id, { name: form.value.name, labels: parseLabels(form.value.labels) }), 'Changes saved')) && emit('changed')
async function remove() {
  if (!(await confirm(`Delete ${props.asset.name}?`, { text: 'All its data goes too. This cannot be undone.' }))) return
  if (await run(() => api.deleteDevice(props.asset.id), `Deleted ${props.asset.name}`)) {
    emit('close')
    emit('changed')
  }
}
</script>

<template>
  <Modal :title="asset.name" side v-model:error="error" @close="emit('close')">
    <p class="facts">
      <span>{{ nameOf(asset.ownerWorkspace) }}</span>
      <span v-for="(v, k) in asset.labels" :key="k" class="tag">{{ k }}={{ v }}</span>
    </p>
    <div class="tabs" role="tablist">
      <button v-for="t in tabs" :key="t" type="button" role="tab" :aria-selected="tab === t" @click="tab = t">{{ TABS[t] }}</button>
    </div>

    <template v-if="tab === 'readings'">
      <template v-if="stream">
        <div class="section-head">
          <strong>{{ stream }}</strong>
          <span class="segmented" role="group" aria-label="Time range">
            <button v-for="r in ['1h', '24h', '7d', '30d']" :key="r" type="button" :aria-pressed="range === r" @click="range = r">{{ r }}</button>
          </span>
        </div>
        <div class="panel-chart">
          <ChartWidget :key="stream" :widget="chart" :device-ids="[asset.id]" :names="{ [asset.id]: asset.name }" :window="span" :timezone="zone" :tick="tick" :editing="false" />
        </div>
      </template>
      <table>
        <thead><tr><th>Stream</th><th class="n">Latest</th><th>When</th></tr></thead>
        <tbody>
          <tr v-for="s in streams" :key="s" :class="{ clickable: drawable(s), on: s === stream }" @click="drawable(s) && (picked = s)">
            <td><button v-if="drawable(s)" class="link code" :aria-pressed="s === stream" title="Show its chart">{{ s }}</button><code v-else>{{ s }}</code></td>
            <td class="n">{{ show(s) }}</td>
            <td :title="when(latest[s]!.ts)">{{ ago(latest[s]!.ts) }}</td>
          </tr>
          <tr v-if="!streams.length"><td colspan="3" class="empty">{{ loading ? 'Loading…' : 'No data yet. Flows and calculations can write results here.' }}</td></tr>
        </tbody>
      </table>
    </template>
    <RelationPanel v-else-if="tab === 'relations'" :thing="asset" :can-edit="canEdit" :bump="tick" />
    <PositionEditor v-else-if="tab === 'position'" :key="String(canEdit)" :resource-id="asset.id" :labels="asset.labels" :can-edit="canEdit" @saved="emit('changed')" />
    <StretchPanel v-else-if="tab === 'road'" :resource="asset.id" :can-edit="canEdit" :bump="bump + tick" />
    <RadarPanel v-else-if="tab === 'radar'" :resource="asset.id" :can-edit="canEdit" :bump="bump + tick" />
    <AlertPanel v-else-if="tab === 'alerts'" :resource="asset.id" :bump="tick" />
    <AttributesPanel v-else-if="tab === 'attributes'" :bump="bump" :resource-id="asset.id" :is-device="false" :can-server="canEdit" :can-shared="false" />
    <template v-else>
      <form class="form" @submit.prevent="save">
        <label class="wide">Name <input v-model="form.name" required maxlength="200" /></label>
        <label class="full">Labels <input v-model="form.labels" placeholder="kind=road-segment, segment=102-east" /></label>
        <button type="submit">Save changes</button>
      </form>
      <h3>Delete</h3>
      <button class="danger" @click="remove">Delete asset</button>
    </template>
  </Modal>
</template>
