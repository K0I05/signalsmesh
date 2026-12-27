<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { toNumber } from '../widgets/format'
import SentList from './SentList.vue'

// A high wind warning that smedge runs: what it does now, its settings and
// its stations. smedge checks new settings and keeps them; what is not set
// here is as in its configuration file.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

interface Choice { name: string; usedBy?: string }
interface Settings {
  stations: string[] | null
  signs: string[] | null
  beacons: string[] | null
  every: string
  threshold: number
  hold: string
  blankAfter: number
  minutes: number
  priority: number
  needDirection: boolean
  stuckAfter: number
  leaveOutFrozen: boolean
  watchOnly: boolean
}
interface Info { settings: Settings; changed: string[]; problem: string; stations: Choice[]; signs: Choice[]; beacons: Choice[] }

// Messages that people send have priority 128.
const BELOW = 100
const ABOVE = 130

const value = (s: string) => props.latest[s]?.value
const on = (s: string) => toNumber(value(s)) === 1
const STATES: Record<string, string> = {
  clear: 'No high wind', high_wind: 'High wind', no_data: 'No valid station', blanked: 'Dark: no valid station for too long',
  off: 'Off: every station is switched off', not_set_up: 'Not set up yet',
}
const state = computed(() => STATES[String(value('wind_state'))] ?? String(value('wind_state')))
const stations = computed(() =>
  (info.value?.settings.stations ?? []).map((name, i) => {
    const s = `station${i + 1}.`
    const known = value(`${s}name`) === name // or its first period has yet to come
    return { n: i + 1, name, enabled: !known || on(`${s}enabled`), valid: known && on(`${s}valid`), gust: known && on(`${s}valid`) ? value(`${s}gust`) : undefined, reason: known ? String(value(`${s}reason`) ?? '') : '', suspect: known && on(`${s}suspect`) }
  }),
)

// ---- settings ----
const minutesOf = (d: string) => [...d.matchAll(/([\d.]+)(h|m|s)/g)].reduce((sum, [, n, u]) => sum + Number(n) * { h: 60, m: 1, s: 1 / 60 }[u as 'h' | 'm' | 's'], 0)
const toForm = (s: Settings, changed: string[]) => ({
  stations: s.stations ?? [], signs: s.signs ?? [], beacons: s.beacons ?? [],
  every: minutesOf(s.every), threshold: s.threshold, hold: minutesOf(s.hold), blankAfter: s.blankAfter,
  minutes: (changed.includes('minutes') ? s.minutes : '') as number | '', priority: s.priority,
  needDirection: s.needDirection, stuckAfter: s.stuckAfter, leaveOutFrozen: s.leaveOutFrozen, watchOnly: s.watchOnly,
})
type Form = ReturnType<typeof toForm>
const info = ref<Info>()
const form = ref<Form>()
const base = ref<Form>()
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const changes = computed(() => (form.value && base.value ? (Object.keys(form.value) as (keyof Form)[]).filter((k) => !same(form.value![k], base.value![k])) : []))
function reset() {
  if (!info.value) return
  base.value = toForm(info.value.settings, info.value.changed)
  form.value = toForm(info.value.settings, info.value.changed)
}
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  const next = list.find((a) => a.scope === 'client' && a.key === 'wind')?.value as Info | undefined
  const news = !same(next?.settings, info.value?.settings)
  info.value = next
  if (news || !changes.value.length) reset()
}, { immediate: true })

const listed = (kind: 'stations' | 'signs' | 'beacons') => {
  const all = info.value?.[kind] ?? []
  // One that is chosen but not offered: gone, or not writable in watch-only.
  return [...all, ...(info.value?.settings[kind] ?? []).filter((n) => !all.some((c) => c.name === n)).map((name): Choice => ({ name }))]
}
const auto = computed(() => (form.value ? Math.min(60, Math.max(2, Math.floor((form.value.blankAfter - 1) * form.value.every))) : 0))

const error = ref('')
const busy = ref(false)
async function write(stream: string, v: unknown, done: string) {
  error.value = ''
  busy.value = true
  try {
    await api.sendCommand(props.device, { name: 'write', params: { stream, value: v }, ttl: '5m' })
    say(done)
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function save() {
  const f = form.value!
  const out: Record<string, unknown> = {}
  for (const k of changes.value) out[k] = k === 'every' || k === 'hold' ? `${f[k]}m` : k === 'minutes' ? f.minutes || null : f[k]
  if (base.value!.watchOnly && !f.watchOnly && !(await confirm('Let it use the signs and beacons?', { text: 'From now on the signs show the gust, and the beacons flash in high wind.', action: 'Let it', danger: false }))) return
  await write('settings', out, 'Sent the settings to the edge node')
}
async function toFile() {
  if (await confirm('Go back to the configuration file?', { text: 'Everything that was set here is dropped, also the stations, signs and beacons.', action: 'Go back' })) await write('settings', null, 'Asked the edge node to use its file')
}
const pause = ref(30)

const LABELS: Record<string, string> = {
  stations: 'stations', signs: 'signs', beacons: 'beacons', every: 'period', threshold: 'limit', hold: 'hold', blankAfter: 'periods until dark', minutes: 'expiry', priority: 'operator messages',
  needDirection: 'gusts without a direction', stuckAfter: 'unchanged gusts', leaveOutFrozen: 'frozen stations', watchOnly: 'watch only',
}
const what = (stream: string, v: unknown) => {
  if (stream === 'settings') return v === null ? 'Settings of the configuration file' : `Settings: ${Object.keys(v as object).map((k) => LABELS[k] ?? k).join(', ')}`
  if (stream === 'paused') return v ? `Pause for ${v} min` : 'End the pause'
  const n = /^station(\d+)\.enabled$/.exec(stream)?.[1]
  return n ? `Station ${n} ${v ? 'on' : 'off'}` : undefined
}
</script>

<template>
  <h3>High wind warning</h3>
  <p>
    <strong>{{ state }}</strong>
    <span v-if="value('gust') !== undefined && value('display') && value('display') !== '---'" class="hint"> · {{ value('gust') }} km/h at {{ value('governing_station') }}</span>
    <span v-if="on('beacons_on')" class="hint"> · beacons flash</span>
    <span v-if="info?.settings.watchOnly" class="pill">watch only</span>
    <span v-if="on('paused')" class="pill">paused</span>
  </p>
  <p v-if="info?.problem" class="error">The edge node could not use the settings made here: {{ info.problem }}. Save them anew.</p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <p v-if="!info" class="hint">The edge node has not sent its settings yet. It may need an update.</p>
  <template v-if="info && form">
    <table v-if="stations.length">
      <thead><tr><th>Station</th><th class="n">Gust</th><th>State</th><th></th></tr></thead>
      <tbody>
        <tr v-for="s in stations" :key="s.name">
          <td>{{ s.name }}</td>
          <td class="n">{{ s.gust === undefined ? '' : `${s.gust} km/h` }}</td>
          <td>{{ !s.enabled ? 'Off for maintenance' : s.valid ? (s.suspect ? 'May be frozen' : 'Valid') : s.reason || 'Not read yet' }}</td>
          <td><button type="button" class="link" :disabled="busy" @click="write(`station${s.n}.enabled`, !s.enabled, s.enabled ? 'Asked to leave it out' : 'Asked to use it again')">{{ s.enabled ? 'Switch off' : 'Switch on' }}</button></td>
        </tr>
      </tbody>
    </table>
    <form class="form" @submit.prevent="write('paused', on('paused') ? 0 : pause, on('paused') ? 'Asked to go on' : 'Asked to pause')">
      <label v-if="!on('paused')">Minutes <input v-model.number="pause" type="number" min="1" max="1440" required /></label>
      <button type="submit" class="secondary" :disabled="busy">{{ on('paused') ? 'End the pause' : 'Keep signs and beacons dark' }}</button>
    </form>

    <h3>Settings</h3>
    <form class="form wind-settings" @submit.prevent="save">
      <fieldset v-for="[kind, title] in ([['stations', 'Stations'], ['signs', 'Signs'], ['beacons', 'Beacons']] as const)" :key="kind">
        <legend>{{ title }}</legend>
        <label v-for="c in listed(kind)" :key="c.name" class="check">
          <input v-model="form[kind]" type="checkbox" :value="c.name" :disabled="!!c.usedBy && !form[kind].includes(c.name)" />
          <span>{{ c.name }} <span v-if="c.usedBy" class="hint">used by {{ c.usedBy }}</span></span>
        </label>
        <span v-if="!listed(kind).length" class="hint">None in the edge node's configuration{{ kind === 'stations' ? '' : ' that is writable' }}.</span>
      </fieldset>
      <label>High wind from (km/h) <input v-model.number="form.threshold" type="number" min="1" max="350" required /></label>
      <label>Look every (minutes) <input v-model.number="form.every" type="number" min="1" max="15" step="any" required /></label>
      <label>Goes on after the last such gust (minutes) <input v-model.number="form.hold" type="number" min="1" max="1440" step="any" required /></label>
      <label>Dark after periods without a station <input v-model.number="form.blankAfter" type="number" min="2" max="100" required /></label>
      <label>Expires if not renewed (minutes) <input v-model.number="form.minutes" type="number" min="2" max="60" :placeholder="`${info.changed.includes('minutes') ? auto : info.settings.minutes}`" /></label>
      <label>An operator's message on a sign
        <select :value="form.priority > 128 ? 'replaced' : 'stays'" @change="form.priority = ($event.target as HTMLSelectElement).value === 'stays' ? BELOW : ABOVE">
          <option value="stays">stays up</option>
          <option value="replaced">is replaced by the gust</option>
        </select>
      </label>
      <label>A gust without a direction
        <select v-model="form.needDirection"><option :value="false">counts</option><option :value="true">does not count</option></select>
      </label>
      <label>A station that seems frozen at 0
        <select v-model="form.leaveOutFrozen"><option :value="false">still counts, with an alarm</option><option :value="true">does not count</option></select>
      </label>
      <label>Leave out a gust unchanged for more periods than <input v-model.number="form.stuckAfter" type="number" min="0" max="1000" required title="0 never does" /></label>
      <label class="check full"><input v-model="form.watchOnly" type="checkbox" /> <span>Watch only: report, but leave the signs and beacons alone</span></label>
      <div class="full approval-answer">
        <button type="submit" :disabled="busy || !changes.length">Save</button>
        <button v-if="changes.length" type="button" class="secondary" @click="reset">Undo</button>
        <button v-if="info.changed.length && !changes.length" type="button" class="link" :disabled="busy" @click="toFile">Use the configuration file's settings</button>
      </div>
    </form>
    <p class="hint">A sign or beacon that is taken out goes dark. What the edge node may write to is set in its configuration file.</p>
  </template>
  <SentList :commands="commands" :what="what" />
</template>

<style scoped>
.wind-settings fieldset { flex: 1 1 160px; align-self: stretch; border: 1px solid var(--line); border-radius: 6px; padding: 8px 12px; display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.wind-settings legend { font-size: 13px; padding: 0 4px; }
.wind-settings fieldset .check { flex-direction: row; align-items: center; flex: none; }
.wind-settings .full { flex: 1 1 100%; }
</style>
