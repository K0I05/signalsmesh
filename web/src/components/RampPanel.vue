<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import SentList from './SentList.vue'

// A ramp meter: what each metered lane does and why, the main road beside
// it, and commands for it. smedge keeps a command going until its time is up.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

interface RampInfo { version: number; lanes: { number: number; minRate: number; maxRate: number }[]; plans: number; refresh: number; writable: boolean }
const info = ref<RampInfo>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'ramp')?.value as RampInfo | undefined
}, { immediate: true })

const value = (stream: string) => props.latest[stream]?.value
const words = (stream: string) => String(value(stream) ?? '').replaceAll('_', ' ')
const lanes = computed(() =>
  Object.keys(props.latest)
    .flatMap((k) => /^lane(\d+)\.interval$/.exec(k)?.[1] ?? [])
    .map(Number)
    .sort((a, b) => a - b),
)
const road = computed(() =>
  ([['Flow', 'mainline.flow', 'vehicles/h a lane'], ['Occupancy', 'mainline.occupancy', '%'], ['Speed', 'mainline.speed', 'km/h']] as const)
    .filter(([, k]) => value(k) !== undefined)
    .map(([name, k, unit]) => `${name} ${value(k)} ${unit}`),
)
const broken = computed(() => [
  ...Object.keys(props.latest).filter((k) => /^mainline\d+\.status$/.test(k) && value(k) !== 'working').sort().map((k) => `Main road lane ${k.slice(8).split('.')[0]}: ${words(k)}`),
  ...lanes.value.filter((n) => value(`lane${n}.demand_detector`) !== undefined && value(`lane${n}.demand_detector`) !== 'ok').map((n) => `Ramp lane ${n}, demand detector: ${words(`lane${n}.demand_detector`)}`),
])

const ACTIONS = {
  fixed_rate: 'Meter at a fixed rate',
  traffic_responsive: 'Meter by the traffic on the main road',
  rest_in_green: 'Stop metering, show green',
  dark: 'Turn the signals off',
  emergency_green: 'Emergency green',
  release: 'End the command, back to the meter’s own schedule',
}
type Action = keyof typeof ACTIONS
const form = ref({ lane: 0, action: 'fixed_rate' as Action, rate: 600, vehiclesPerGreen: 1, plan: 1, minutes: 60 })
const limits = computed(() => {
  const l = (info.value?.lanes ?? []).filter((x) => !form.value.lane || x.number === form.value.lane)
  const most = l.map((x) => x.maxRate).filter(Boolean)
  return { min: Math.max(1, ...l.map((x) => x.minRate)), max: most.length ? Math.min(...most) : 65535 }
})
const meters = computed(() => form.value.action === 'fixed_rate' || form.value.action === 'traffic_responsive')

const describe = (v: Partial<typeof form.value>) => {
  const where = v.lane ? `Lane ${v.lane}` : 'All lanes'
  const what = ACTIONS[v.action as Action] ?? v.action
  const rate = v.action === 'fixed_rate' ? `, ${v.rate} vehicles/h` : v.action === 'traffic_responsive' ? `, plan ${v.plan ?? 1}` : ''
  return `${where}: ${what}${rate}${v.action === 'release' ? '' : `, for ${v.minutes ?? 60} min`}`
}
const what = (stream: string, v: unknown) => (stream === 'meter' ? describe((v ?? {}) as Partial<typeof form.value>) : undefined)

const error = ref('')
const busy = ref(false)
async function send() {
  const { lane, action, rate, vehiclesPerGreen, plan, minutes } = form.value
  const v: Record<string, unknown> = { action }
  if (lane) v.lane = lane
  if (action === 'fixed_rate') v.rate = rate
  if (action === 'traffic_responsive') v.plan = plan
  if (meters.value) v.vehiclesPerGreen = vehiclesPerGreen
  if (action !== 'release') v.minutes = minutes
  if ((action === 'dark' || action === 'emergency_green') && !(await confirm(`${describe(v)}?`, { text: 'Vehicles then enter the road without being held back.' }))) return
  error.value = ''
  busy.value = true
  try {
    await api.sendCommand(props.device, { name: 'write', params: { stream: 'meter', value: v }, ttl: '2m' })
    say('Command sent to the ramp meter')
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <table v-if="lanes.length">
    <thead><tr><th>Lane</th><th>Signal</th><th>Rate</th><th>Does</th><th>Told by</th><th>Queue</th></tr></thead>
    <tbody>
      <tr v-for="n in lanes" :key="n">
        <td>{{ n }}</td>
        <td>{{ words(`lane${n}.interval`) }}</td>
        <td>{{ value(`lane${n}.rate`) ? `${value(`lane${n}.rate`)} vehicles/h` : 'not metering' }}</td>
        <td>{{ words(`lane${n}.action`) }}</td>
        <td>{{ words(`lane${n}.source`) }}</td>
        <td>{{ value(`lane${n}.queue`) === undefined ? '' : value(`lane${n}.queue`) ? 'yes' : 'no' }}</td>
      </tr>
    </tbody>
  </table>
  <p v-if="road.length" class="hint">Main road: {{ road.join(', ') }}.</p>
  <template v-if="broken.length">
    <h3>Faults</h3>
    <ul><li v-for="b in broken" :key="b">{{ b }}</li></ul>
  </template>

  <template v-if="info?.writable">
    <h3>Command the meter</h3>
    <p v-if="!info.refresh" class="hint">This meter would keep a command for ever if the network failed, so it gets none. Set its communications refresh threshold first.</p>
    <template v-else>
      <p class="hint">What is set by hand at the cabinet comes first. If the network or the edge node fails, the meter goes back to its own schedule {{ info.refresh }} seconds later.</p>
      <form class="form" @submit.prevent="send">
        <label>Lane
          <select v-model.number="form.lane">
            <option :value="0">All</option>
            <option v-for="l in info.lanes" :key="l.number" :value="l.number">{{ l.number }}</option>
          </select>
        </label>
        <label class="wide">Action
          <select v-model="form.action"><option v-for="(name, a) in ACTIONS" :key="a" :value="a">{{ name }}</option></select>
        </label>
        <label v-if="form.action === 'fixed_rate'">Vehicles an hour <input v-model.number="form.rate" type="number" :min="limits.min" :max="limits.max" required /></label>
        <label v-if="form.action === 'traffic_responsive'">Plan <input v-model.number="form.plan" type="number" min="1" :max="info.plans || 255" required /></label>
        <label v-if="meters">Vehicles per green <input v-model.number="form.vehiclesPerGreen" type="number" min="1" max="255" required /></label>
        <label v-if="form.action !== 'release'">Minutes <input v-model.number="form.minutes" type="number" min="1" max="1440" required /></label>
        <button type="submit" :disabled="busy">Send to the meter</button>
      </form>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
    </template>
  </template>
  <p v-else-if="info" class="hint">This ramp meter is read-only. To command it from here, set writable for it in the edge node's configuration.</p>
  <SentList :commands="commands" :what="what" />
</template>
