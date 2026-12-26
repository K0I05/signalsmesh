<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { CONTROLLED_BY, parsePlan, patternCommand, planName } from '../signal'
import { ago } from '../widgets/format'
import SentList from './SentList.vue'

// A field master: the sections of signals that it steers, how each signal
// does, and a form to have a section run another pattern for a while.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

interface Master {
  sections: { section: number; name: string; cycles: number[] }[]
  intersections: { intersection: number; section: number; name: string }[]
  patterns: number
  backupTime: number
  writable: boolean
  allowFlash: boolean
}
const info = ref<Master>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'signalMaster')?.value as Master | undefined
}, { immediate: true })

const text = (stream: string) => String(props.latest[stream]?.value ?? '')
// Every value comes at least once a minute.
const clock = ref(Date.now())
const timer = setInterval(() => (clock.value = Date.now()), 5000)
onUnmounted(() => clearInterval(timer))
const newest = computed(() => Math.max(0, ...(info.value?.sections ?? []).map((s) => Date.parse(props.latest[`section${s.section}.mode`]?.ts ?? '') || 0)))
const stale = computed(() => clock.value - newest.value > 180_000)

const MODES: Record<string, string> = {
  manual: 'set by hand at the master', central: 'commanded by a central system', schedule: "the master's schedule", algorithm: 'the traffic it measures',
  schedule_after_algorithm: "the master's schedule", none: 'nothing, so the signals follow their own schedules', other: 'another source',
}
const sections = computed(() =>
  (info.value?.sections ?? []).map((s) => {
    const get = (k: string) => text(`section${s.section}.${k}`)
    return { ...s, plan: get('plan'), mode: MODES[get('mode')] ?? '', failed: Number(get('failed_intersections')) || 0, command: get('command'), left: Number(get('command_minutes_left')) || 0 }
  }),
)
const signals = computed(() =>
  (info.value?.intersections ?? []).map((x) => {
    const get = (k: string) => text(`intersection${x.intersection}.${k}`)
    const comm = get('communication')
    return { ...x, reached: comm === 'ok', plan: comm === 'ok' ? get('plan') : comm === 'no_answer' ? 'does not answer' : 'not asked yet', control: get('control') === 'system' ? 'on command' : (CONTROLLED_BY[get('control')] ?? ''), alarms: get('alarms') }
  }),
)

const form = ref({ section: 0, pattern: '', minutes: 60 })
const chosen = computed(() => sections.value.find((s) => s.section === form.value.section))
const patterns = computed(() => (chosen.value?.cycles ?? []).map((cycle, i) => ({ number: i + 1, cycle })).filter((p) => p.cycle))
watch(info, (s) => {
  if (s && !s.sections.some((x) => x.section === form.value.section)) form.value.section = s.sections[0]?.section ?? 0
})
watch(patterns, (list) => {
  if (!['free', 'flash'].includes(form.value.pattern) && !list.some((p) => String(p.number) === form.value.pattern)) form.value.pattern = String(list[0]?.number ?? 'free')
})

const error = ref('')
const busy = ref(false)
async function write(value: unknown, done: string) {
  error.value = ''
  busy.value = true
  try {
    // An order to signals must not turn up later than the person expects.
    await api.sendCommand(props.device, { name: 'write', params: { stream: 'pattern', value }, ttl: '1m' })
    say(done)
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function run() {
  const { section, minutes } = form.value
  const pattern = parsePlan(form.value.pattern)
  const flash = pattern === 'flash'
  const count = signals.value.filter((x) => x.section === section).length
  const text = `This changes ${count} ${count === 1 ? 'signal' : 'signals'} for ${minutes} min. Then the master chooses again.` + (flash ? ' All approaches flash meanwhile, and nobody gets a green.' : '')
  const title = flash ? `Put section ${section} in flash?` : `Run ${planName(pattern)} in section ${section}?`
  if (await confirm(title, { text, action: flash ? 'Flash' : 'Run', danger: flash })) await write({ section, pattern, minutes }, 'Sent to the master')
}
const giveBack = (section: number) => write({ section, pattern: null }, 'Asked the master to choose again')
const what = (stream: string, value: unknown) => (stream === 'pattern' ? patternCommand(value) : undefined)
</script>

<template>
  <p v-if="!info" class="hint">smedge has not said yet what this master looks after.</p>
  <template v-else>
    <p v-if="stale" class="error" role="status">{{ newest ? `Last read ${ago(new Date(newest).toISOString())}. What runs now is not known.` : 'Not read yet.' }}</p>
    <h3>Sections</h3>
    <div class="signal-plans">
      <table>
        <thead><tr><th>Section</th><th>Runs</th><th>Chosen by</th><th></th></tr></thead>
        <tbody>
          <tr v-for="s in sections" :key="s.section">
            <td>{{ s.section }} {{ s.name }}<div v-if="s.failed" class="error">{{ s.failed }} out of reach</div></td>
            <td>{{ stale ? 'not known' : s.plan }}</td>
            <td>{{ s.mode }}<div v-if="s.command" class="hint">{{ s.left ? `${s.left} min left` : 'not by this edge node' }}</div></td>
            <td class="actions"><button v-if="info.writable && s.command && s.left" type="button" class="small" :disabled="busy" @click="giveBack(s.section)">Hand back</button></td>
          </tr>
        </tbody>
      </table>
    </div>

    <h3>Change a section</h3>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="!info.writable" class="hint">This master is read-only. To change its patterns from here, set <code>writable: true</code> for it in smedge's configuration.</p>
    <p v-else-if="!info.backupTime" class="hint">The master has no backup time, so it would keep a command for ever if the edge node stopped. Set ssmUnitBackupTime on the master to command it from here.</p>
    <form v-else class="form" @submit.prevent="run">
      <label>Section
        <select v-model="form.section"><option v-for="s in info.sections" :key="s.section" :value="s.section">{{ s.section }} {{ s.name }}</option></select>
      </label>
      <label>Run
        <select v-model="form.pattern">
          <option v-for="p in patterns" :key="p.number" :value="String(p.number)">Pattern {{ p.number }}, {{ p.cycle }} s cycle</option>
          <option value="free">Free, no fixed cycle</option>
          <option v-if="info.allowFlash" value="flash">Flash</option>
        </select>
      </label>
      <label>Minutes <input v-model.number="form.minutes" type="number" min="1" max="1440" required /></label>
      <button type="submit" :disabled="busy">Run</button>
    </form>
    <SentList :commands="commands" :what="what" />

    <h3>Signals</h3>
    <div class="signal-plans">
      <table>
        <thead><tr><th>Signal</th><th>Section</th><th>Runs</th><th>Alarms</th></tr></thead>
        <tbody>
          <tr v-for="x in signals" :key="x.intersection">
            <td>{{ x.intersection }} {{ x.name }}</td>
            <td>{{ x.section }}</td>
            <td><span :class="{ error: !x.reached }">{{ stale ? 'not known' : x.plan }}</span><div v-if="x.reached && x.control && !stale" class="hint">{{ x.control }}</div></td>
            <td>{{ x.reached ? x.alarms || 'none' : '' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </template>
</template>
