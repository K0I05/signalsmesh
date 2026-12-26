<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { ago } from '../widgets/format'
import SentList from './SentList.vue'

// A traffic signal controller: which phases are green, what plan runs and
// why, and a form to have it run another for a while.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

interface Phase { phase: number; ring: number; minGreen: number; maxGreen: number; yellow: number; red: number }
interface Pattern { pattern: number; cycle: number; offset: number; splits?: number[]; coordinated?: number[] }
interface Signal {
  phases: Phase[]
  rings: number[][]
  patterns: Pattern[]
  backupTime: number
  strategies?: { strategy: number; text: string; phases: number[] }[]
  writable: boolean
  allowFlash: boolean
}

// How the intersection is programmed, which smedge keeps in an attribute.
const info = ref<Signal>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'signal')?.value as Signal | undefined
}, { immediate: true })

const text = (stream: string) => String(props.latest[stream]?.value ?? '')
const set = (stream: string) => new Set(text(stream).split(', ').filter(Boolean).map(Number))
// Every value comes at least once a minute, so an old one means that the
// signal can't be read, and what it shows now isn't known.
const clock = ref(Date.now())
const timer = setInterval(() => (clock.value = Date.now()), 5000)
onUnmounted(() => clearInterval(timer))
const newest = computed(() => Math.max(0, ...['phases_green', 'vehicle_calls', 'control', 'plan'].map((s) => Date.parse(props.latest[s]?.ts ?? '') || 0)))
const stale = computed(() => clock.value - newest.value > 150_000)
const flashing = computed(() => !['', 'none'].includes(text('flash')))

const rings = computed(() => {
  const [green, yellow, walk, clear, cars, people] = ['phases_green', 'phases_yellow', 'phases_walk', 'phases_ped_clear', 'vehicle_calls', 'ped_calls'].map(set)
  return (info.value?.rings ?? []).map((ring) =>
    ring.map((p) => ({
      phase: p,
      color: stale.value ? 'unknown' : flashing.value ? 'flash' : green!.has(p) ? 'green' : yellow!.has(p) ? 'yellow' : 'red',
      notes: stale.value ? [] : [walk!.has(p) && 'walk', clear!.has(p) && "don't walk, clearing", cars!.has(p) && 'vehicle waiting', people!.has(p) && 'person waiting'].filter(Boolean),
    })),
  )
})
const COLORS = { green: 'Green', yellow: 'Yellow', red: 'Red', flash: 'Flashing', unknown: 'Not known' }
const words = (s: string) => s.replaceAll('_', ' ')
const BY: Record<string, string> = {
  system: 'commanded by a central system', standby: 'on its own schedule, after a command', backup: 'on its own schedule, without word from a central system',
  manual: 'set by hand', timebase: 'on its own schedule', interconnect: 'by its interconnect', interconnect_backup: 'on its own, as the interconnect failed', other: '',
}
const facts = computed(() => {
  const out: [string, string][] = [['Runs', [text('plan'), BY[text('control')]].filter(Boolean).join(', ')]]
  if (!['', 'commanded'].includes(text('free_reason'))) out.push(['Free because', words(text('free_reason'))])
  if (flashing.value) out.push(['Flashing because of', words(text('flash'))])
  if (text('preempt')) out.push(['Preempt', `${text('preempt')}, ${words(text('preempt_state'))}`])
  out.push(['Alarms', text('alarms') || 'none'])
  if (text('failed_detectors')) out.push(['Failed detectors', text('failed_detectors')])
  if (Number(props.latest.priority_requests?.value)) out.push(['Priority requests', text('priority_requests')])
  return out
})
const command = computed(() => text('command'))
const left = computed(() => Number(props.latest.command_minutes_left?.value ?? 0))

const pattern = ref('')
const minutes = ref(60)
const bus = ref({ strategy: 0, arrive: 30, vehicle: '' })
watch(info, (s) => {
  if (!s) return
  const names = [...s.patterns.map((p) => String(p.pattern)), 'free', ...(s.allowFlash ? ['flash'] : [])]
  if (!names.includes(pattern.value)) pattern.value = names[0]!
  if (!s.strategies?.some((x) => x.strategy === bus.value.strategy)) bus.value.strategy = s.strategies?.[0]?.strategy ?? 0
})

const error = ref('')
const busy = ref(false)
async function write(stream: string, value: unknown, done: string) {
  error.value = ''
  busy.value = true
  try {
    // An order to a signal must not turn up later than the person expects.
    await api.sendCommand(props.device, { name: 'write', params: { stream, value }, ttl: stream === 'priority' ? '10s' : '1m' })
    say(done)
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const planName = (p: unknown) => (typeof p === 'number' ? `pattern ${p}` : String(p))
async function run() {
  const p = /^\d+$/.test(pattern.value) ? Number(pattern.value) : pattern.value
  const text = `It keeps to it for ${minutes.value} min, then goes back to its own schedule.` + (p === 'flash' ? ' All approaches flash meanwhile, and nobody gets a green.' : '')
  if (await confirm(p === 'flash' ? 'Put this signal in flash?' : `Run ${planName(p)} on this signal?`, { text, action: p === 'flash' ? 'Flash' : 'Run', danger: p === 'flash' }))
    await write('pattern', { pattern: p, minutes: minutes.value }, 'Sent to the signal')
}
const giveBack = () => write('pattern', null, 'Asked the signal to go back to its own schedule')
const ask = () => write('priority', { ...bus.value }, 'Request sent to the signal')

function what(stream: string, value: unknown) {
  if (stream === 'priority') return `Priority, strategy ${(value as { strategy?: number } | null)?.strategy ?? ''}`
  if (stream !== 'pattern') return
  const v = value as { pattern?: unknown; minutes?: number } | number | string | null
  const p = v !== null && typeof v === 'object' ? v.pattern : v
  return p == null ? 'Back to its own schedule' : `Run ${planName(p)}${v !== null && typeof v === 'object' && v.minutes ? ` for ${v.minutes} min` : ''}`
}
</script>

<template>
  <p v-if="stale" class="error" role="status">{{ newest ? `Last read ${ago(new Date(newest).toISOString())}. What it shows now is not known.` : 'Not read yet.' }}</p>
  <div class="signal-rings">
    <div v-for="(ring, i) in rings" :key="i" class="signal-ring">
      <span class="hint">Ring {{ i + 1 }}</span>
      <div v-for="p in ring" :key="p.phase" :class="['signal-phase', p.color]">
        <strong>{{ p.phase }}</strong> <span>{{ COLORS[p.color as keyof typeof COLORS] }}</span>
        <small v-for="n in p.notes" :key="String(n)">{{ n }}</small>
      </div>
    </div>
  </div>
  <p class="hint">Phases by number. The colors can be a few seconds behind the street.</p>
  <table><tbody><tr v-for="[k, v] in facts" :key="k"><td>{{ k }}</td><td>{{ v }}</td></tr></tbody></table>

  <template v-if="info">
    <h3>Timing plan</h3>
    <p v-if="command"><strong>Commanded: {{ command }}</strong> <span class="hint">{{ left ? `${left} min left` : 'not by this edge node; it can be changed here once that ends' }}</span></p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="!info.writable" class="hint">This signal is read-only. To change its plan from here, set <code>writable: true</code> for it in smedge's configuration.</p>
    <p v-else-if="!info.backupTime" class="hint">The controller has no backup time, so it would keep a command for ever if the edge node stopped. Set unitBackupTime on the controller to command it from here.</p>
    <form v-else class="form" @submit.prevent="run">
      <label>Run
        <select v-model="pattern">
          <option v-for="p in info.patterns" :key="p.pattern" :value="String(p.pattern)">Pattern {{ p.pattern }}, {{ p.cycle }} s cycle</option>
          <option value="free">Free, no fixed cycle</option>
          <option v-if="info.allowFlash" value="flash">Flash</option>
        </select>
      </label>
      <label>Minutes <input v-model.number="minutes" type="number" min="1" max="1440" required /></label>
      <button type="submit" :disabled="busy">Run</button>
      <button v-if="command && left" type="button" class="secondary" :disabled="busy" @click="giveBack">Back to its own schedule</button>
    </form>
    <form v-if="info.writable && info.strategies?.length" class="form" @submit.prevent="ask">
      <label>Priority for
        <select v-model="bus.strategy"><option v-for="s in info.strategies" :key="s.strategy" :value="s.strategy">{{ s.text || `Strategy ${s.strategy}` }}, phase {{ s.phases.join(', ') }}</option></select>
      </label>
      <label>Arrives in seconds <input v-model.number="bus.arrive" type="number" min="1" max="600" required /></label>
      <label>Vehicle <input v-model="bus.vehicle" maxlength="17" placeholder="BUS-12" /></label>
      <button type="submit" class="secondary" :disabled="busy">Ask for a green</button>
    </form>
    <SentList :commands="commands" :what="what" />

    <h3>Programmed patterns</h3>
    <div v-if="info.patterns.length" class="signal-plans">
      <table>
        <thead><tr><th>Pattern</th><th>Cycle</th><th>Offset</th><th v-for="p in info.phases" :key="p.phase">Ph {{ p.phase }}</th></tr></thead>
        <tbody>
          <tr v-for="p in info.patterns" :key="p.pattern">
            <td>{{ p.pattern }}</td><td>{{ p.cycle }} s</td><td>{{ p.offset }} s</td>
            <td v-for="(x, i) in info.phases" :key="x.phase"><component :is="p.coordinated?.includes(x.phase) ? 'strong' : 'span'">{{ p.splits?.[i] ?? '' }}</component></td>
          </tr>
        </tbody>
      </table>
    </div>
    <p class="hint">{{ info.patterns.length ? 'Seconds for each phase, with its yellow and red. Coordinated phases are bold.' : 'The controller has none, so it runs free.' }}</p>
  </template>
  <p v-else class="hint">smedge has not said yet how this intersection is programmed.</p>
</template>
