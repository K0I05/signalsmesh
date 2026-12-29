<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { ApiError, api, type CameraImage, type SharedLink } from '../api'
import { brand, logo } from '../brand'
import { stop } from '../road'
import { provideReader, visitorReader } from '../reader'
import PictureViewer from '../components/PictureViewer.vue'
import Dashboard from './Dashboard.vue'

const token = String(useRoute().params.token)
const data = ref<SharedLink | null>(null)
const error = ref('')

async function load() {
  try {
    data.value = await api.sharedLink(token)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
    if (!(e instanceof ApiError) || e.status !== 404) return // keep what is shown until the next try
    data.value = null // revoked or expired while open
    picked.value = null
    viewing.value = null
  }
}

// ---- history of one stream over the last day ----
const W = 600
const H = 160
const picked = ref<{ id: string; name: string; stream: string } | null>(null)
const pts = ref<{ t: number; v: number }[]>([])
const chartError = ref('')
let asked = 0
async function show(id: string, name: string, stream: string) {
  const mine = ++asked // a slower, earlier answer must not replace a newer one
  picked.value = { id, name, stream }
  pts.value = []
  chartError.value = ''
  try {
    const bs = await api.sharedBuckets(token, id, stream, new Date(Date.now() - 864e5), '10m')
    if (mine === asked) pts.value = bs.map((b) => ({ t: +new Date(b.ts), v: b.value }))
  } catch (e) {
    if (mine === asked) chartError.value = (e as Error).message
  }
}
const chart = computed(() => {
  if (pts.value.length < 2) return null
  const vs = pts.value.map((p) => p.v)
  const [lo, hi] = [Math.min(...vs), Math.max(...vs)]
  const [t0, t1] = [pts.value[0].t, pts.value[pts.value.length - 1].t]
  const line = pts.value.map((p) => `${(((p.t - t0) / (t1 - t0)) * W).toFixed(1)},${(H - 6 - ((p.v - lo) / (hi - lo || 1)) * (H - 12)).toFixed(1)}`).join(' ')
  return { line, lo, hi, t0, t1 }
})
// ---- pictures of a camera ----
const reader = provideReader(visitorReader(token, () => data.value!))
const viewing = ref<{ id: string; name: string; start: CameraImage } | null>(null)
async function look(id: string, name: string) {
  try {
    const start = (await reader.images(id, { limit: 1 })).items[0]
    if (start) viewing.value = { id, name, start }
    else error.value = 'There are no pictures any more.'
  } catch (e) {
    error.value = (e as Error).message
  }
}
const num = (v: number) => String(Number(v.toFixed(2)))
const time = (t: number | string) => new Date(t).toLocaleString()

let timer = 0
onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (document.visibilityState === 'visible' && data.value) load()
  }, 60000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <main class="main" :class="{ 'shared-page': !data?.dashboard }">
    <div class="signin-brand">
      <img v-if="logo" :src="logo" alt="" class="logo" />
      <h1>{{ data ? `Shared by ${data.workspace}` : brand.name }}</h1>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <Dashboard v-if="data?.dashboard" :shared="{ token, page: data }" />
    <p v-if="data?.dashboard && data.expiresAt" class="hint">{{ stop(`This link works until ${time(data.expiresAt)}`) }}</p>
    <template v-if="data && !data.dashboard">
      <p v-if="data.expiresAt" class="hint">{{ stop(`This link works until ${time(data.expiresAt)}`) }}</p>
      <section v-if="picked" class="card detail">
        <div class="section-head">
          <h2>{{ picked.name }}: {{ picked.stream }}, last 24 hours</h2>
          <button class="link" @click="picked = null">Close</button>
        </div>
        <p v-if="chartError" class="error">{{ chartError }}</p>
        <template v-else-if="chart">
          <svg :viewBox="`0 0 ${W} ${H}`" width="100%" role="img" :aria-label="`${picked.stream} from ${num(chart.lo)} to ${num(chart.hi)}`">
            <polyline :points="chart.line" fill="none" stroke="var(--accent)" stroke-width="2" />
          </svg>
          <p class="hint">Between {{ num(chart.lo) }} and {{ num(chart.hi) }}, {{ time(chart.t0) }} to {{ time(chart.t1) }}</p>
        </template>
        <p v-else class="empty">Not enough readings in the last 24 hours for a chart.</p>
      </section>
      <section v-for="d in data.items" :key="d.id" class="card detail">
        <h2>{{ d.name }}</h2>
        <table v-if="Object.keys(d.streams).length">
          <thead><tr><th>Stream</th><th>Latest value</th><th>At</th><th></th></tr></thead>
          <tbody>
            <tr v-for="(p, s) in d.streams" :key="s">
              <td><code>{{ s }}</code></td>
              <td>{{ p.value }}</td>
              <td>{{ time(p.ts) }}</td>
              <td v-if="s === 'image'"><button class="small" @click="look(d.id, d.name)">Pictures</button></td>
              <td v-else><button v-if="typeof p.value === 'number'" class="small" @click="show(d.id, d.name, String(s))">History</button></td>
            </tr>
          </tbody>
        </table>
        <p v-else class="empty">No shared readings yet.</p>
      </section>
      <p v-if="data.truncated" class="hint">Only the first {{ data.items.length }} devices are shown.</p>
      <p v-if="!data.items.length" class="empty">No devices are shared through this link right now.</p>
    </template>
    <PictureViewer v-if="viewing" :device="viewing.id" :name="viewing.name" :start="viewing.start" @close="viewing = null" />
    <p v-if="brand.footer" class="hint footer">{{ brand.footer }}</p>
  </main>
</template>
