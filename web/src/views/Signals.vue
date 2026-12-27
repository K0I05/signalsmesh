<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, type Device, type SignalLog } from '../api'
import { atLimit, findings, onGreen, pct } from '../performance'
import { ago } from '../widgets/format'
import { current, loadWorkspaces, nameOf } from '../workspace'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import ScopeTabs, { type Scope } from '../components/ScopeTabs.vue'
import SignalLogUpload from '../components/SignalLogUpload.vue'

const router = useRouter()
const signals = ref<SignalLog[]>([])
const loading = ref(true)
const error = ref('')
async function load() {
  try {
    ;[signals.value] = await Promise.all([api.signals(), loadWorkspaces()])
    if (!current.value) where.value = 'all'
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
  loading.value = false
}
const where = ref<Scope>('here')
const inScope = ref<Device[]>([])
const devices = computed(() => signals.value.map((s) => s.device))
const search = ref('')
const SIZE = 25
const page = ref(0)
const reset = () => (page.value = 0)

// The phase that does worst on a measure stands for the signal.
type Phase = SignalLog['phases'][number]
function worst(phases: Phase[], of: (p: Phase) => number | null, low = false) {
  let best: { phase: number; v: number } | null = null
  for (const p of phases) {
    const v = of(p)
    if (v !== null && (!best || (low ? v < best.v : v > best.v))) best = { phase: p.phase, v }
  }
  return best
}
const failedShare = (p: Phase) => (p.checked ? (100 * p.failed) / p.checked : null)
const rows = computed(() => {
  const ids = new Set(inScope.value.map((d) => d.id))
  const words = search.value.toLowerCase().split(/[\s,]+/).filter(Boolean)
  return signals.value
    .filter(({ device: d }) => {
      const text = [d.name, ...Object.entries(d.labels).map(([k, v]) => `${k}=${v}`)].join(' ').toLowerCase()
      return ids.has(d.id) && words.every((w) => text.includes(w))
    })
    .map((s) => ({
      ...s,
      failed: worst(s.phases, failedShare),
      limit: worst(s.phases, atLimit),
      green: worst(s.phases, onGreen, true),
      notes: findings(s.phases),
    }))
    // Those that leave most vehicles waiting come first.
    .sort((a, b) => (b.failed?.v ?? -1) - (a.failed?.v ?? -1) || a.device.name.localeCompare(b.device.name))
})
const shown = computed(() => rows.value.slice(page.value * SIZE, (page.value + 1) * SIZE))

onMounted(load)
const timer = setInterval(() => document.hidden || load(), 60000)
onUnmounted(() => clearInterval(timer))

const adding = ref(false)
const added = (device: string, from: string) => router.push({ path: `/signals/${device}`, query: { at: from, hours: '3' } })
const origin = location.origin
</script>

<template>
  <PageHead title="Signals">
    How well traffic signals serve their traffic over the last day. Each column shows the phase that does worst.
    <template #actions><button type="button" class="secondary" @click="adding = true">Add a log file</button></template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <p v-if="loading" class="empty">Loading…</p>
  <template v-else-if="signals.length">
    <div class="cameras-bar">
      <ScopeTabs v-model="where" :items="devices" @shown="(d) => ((inScope = d as Device[]), reset())" />
      <input v-model="search" type="search" placeholder="Name or label" aria-label="Find a signal" @input="reset" />
    </div>
    <table class="card">
      <thead>
        <tr>
          <th>Signal</th>
          <th title="Greens after which vehicles were still waiting">Left vehicles waiting</th>
          <th title="Greens that ran as long as they were allowed to">Greens used up</th>
          <th title="Vehicles that came on green">Lowest arrivals on green</th>
          <th class="opt">Recorded</th>
          <th>Last event</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="s in shown" :key="s.device.id">
          <td>
            <RouterLink :to="`/signals/${s.device.id}`">{{ s.device.name }}</RouterLink>
            <small class="sub">{{ nameOf(s.device.ownerWorkspace) || 'Shared with you' }}</small>
            <small v-if="s.notes.length" class="sub">{{ s.notes[0]!.text }}</small>
          </td>
          <td>{{ pct(s.failed?.v ?? null) }}<small v-if="s.failed?.v" class="sub">phase {{ s.failed.phase }}</small></td>
          <td>{{ pct(s.limit?.v ?? null) }}<small v-if="s.limit?.v" class="sub">phase {{ s.limit.phase }}</small></td>
          <td>{{ pct(s.green?.v ?? null) }}<small v-if="s.green" class="sub">phase {{ s.green.phase }}</small></td>
          <td class="opt">{{ (s.recorded / 3600).toFixed(1) }} h</td>
          <td>{{ ago(s.lastAt) }}</td>
        </tr>
      </tbody>
    </table>
    <p v-if="!rows.length" class="empty">No signals like that here.</p>
    <p v-else class="hint">A dash means not known. Hours are worked out just after they end, so a new signal takes an hour or two to show.</p>
    <Pager v-model="page" :total="rows.length" :size="SIZE" />
  </template>
  <component :is="signals.length ? 'details' : 'section'" v-if="!loading" class="card start cameras-how">
    <summary v-if="signals.length">Record another signal</summary>
    <h2 v-else>Record the first signal</h2>
    <p>The charts come from a log of every change of the lights and detectors. There are three ways to get one:</p>
    <ul>
      <li>
        <strong>The controller speaks NTCIP 1202.</strong> Have the edge node, <code>smedge</code>, watch it by adding two words to the signal in its configuration. It asks
        five times a second, so the times are good to about 0.2 s.
        <pre class="token">ntcip:
  - name: main-and-first
    kind: signal
    address: 192.168.1.50
    token: smd_...
    events: true</pre>
      </li>
      <li>
        <strong>The controller or your central system keeps a high-resolution log.</strong> <button type="button" class="link" @click="adding = true">Add it as a CSV file</button>. Such a log
        is exact to a tenth of a second.
      </li>
      <li>
        <strong>You want to send it by program.</strong> Post the same CSV with the device's token, as often as you like.
        <pre class="token">curl --data-binary @log.csv -H "Authorization: Device smd_..." \
  "{{ origin }}/api/v1/device/signal-events?timezone=America/Halifax"</pre>
      </li>
    </ul>
  </component>
  <SignalLogUpload v-if="adding" @close="adding = false" @added="added" />
</template>
