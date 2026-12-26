<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { fmt } from '../widgets/format'
import SentList from './SentList.vue'

// Street lighting (NTCIP 1213): what is on, what is wrong, and switching and
// dimming it. smedge reads and commands the controller.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

// What the controller switches, which smedge keeps in an attribute.
interface Item { number: number; name?: string; location?: string; pole?: string; zones?: number[] }
interface Info { lights: Item[]; circuits?: Item[]; services?: Item[]; zones?: Item[]; writable: boolean }
const info = ref<Info>()
const loaded = ref(false)
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'lighting')?.value as Info | undefined
  loaded.value = true
}, { immediate: true })

const TITLES = { zone: 'Zone', light: 'Light', circuit: 'Circuit', service: 'Service' }
type Kind = keyof typeof TITLES
const LISTS = { zone: 'zones', light: 'lights', circuit: 'circuits', service: 'services' } as const
const items = (kind: Kind) => info.value?.[LISTS[kind]] ?? []
const nameOf = (kind: Kind, i: Item) => i.name || `${TITLES[kind]} ${i.number}`

const read = (stream: string) => props.latest[stream]?.value
const show = (stream: string, unit: string) => (props.latest[stream] ? fmt(read(stream), { options: { unit } } as never) : '')
const words = (v: unknown) => String(v ?? '').replaceAll('_', ' ')
const faults = computed(() => String(read('faults') ?? '').split('\n').filter(Boolean))
const zoneNames = (l: Item) => (l.zones ?? []).map((n) => nameOf('zone', items('zone').find((z) => z.number === n) ?? { number: n })).join(', ')
// Lights without streams of their own are left out in the edge node's settings.
const lights = computed(() => items('light').filter((l) => props.latest[`light${l.number}.status`]))
const SWITCH_MODES: Record<string, string> = {
  schedule: 'follows its schedule', none: 'no schedule', adaptive: 'adaptive', permanent_on: 'kept on', permanent_off: 'kept off',
  transitory_on: 'on until the next scheduled change', transitory_off: 'off until the next scheduled change', timed_on: 'on for a time', timed_off: 'off for a time',
}

const error = ref('')
const busy = ref(false)
const target = ref('')
watch(info, () => {
  const all = (Object.keys(TITLES) as Kind[]).flatMap((k) => items(k).map((i) => `${k} ${i.number}`))
  if (!all.includes(target.value)) target.value = all[0] ?? ''
})
const form = ref({ action: 'on', level: '' as number | '', last: 'next', minutes: 60 })
const ACTIONS = { on: 'Switch on', off: 'Switch off', schedule: 'Follow the schedule', none: 'Follow no schedule', '': 'Only set the level' }
const switches = computed(() => form.value.action === 'on' || form.value.action === 'off')
const dims = computed(() => form.value.action !== 'off')

async function send() {
  const [kind, n] = target.value.split(' ') as [Kind, string]
  const item = items(kind).find((i) => i.number === Number(n))
  if (!item) return
  const { action, level, last, minutes } = form.value
  const value = {
    [kind]: item.number,
    ...(action ? { switch: action } : {}),
    ...(dims.value && level !== '' ? { level } : {}),
    ...(switches.value && last === 'minutes' ? { minutes } : {}),
    ...(switches.value && last === 'hold' ? { hold: true } : {}),
  }
  if (action === 'off' && !(await confirm(`Switch off ${nameOf(kind, item)}?`, { text: 'The road may go dark.', action: 'Switch off' }))) return
  error.value = ''
  busy.value = true
  try {
    await api.sendCommand(props.device, { name: 'write', params: { stream: 'lights', value }, ttl: '10m' })
    say('Sent to the lighting controller')
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const what = (stream: string, value: unknown) => {
  if (stream !== 'lights') return /^(zone|light|circuit|service)\d+\.(on|level)$/.test(stream) ? `${stream}: ${value}` : undefined
  const v = (value ?? {}) as Record<string, unknown>
  const kind = (Object.keys(TITLES) as Kind[]).find((k) => v[k])
  if (!kind) return undefined
  const done = [v.switch ? ACTIONS[v.switch as keyof typeof ACTIONS] : '', v.level === undefined ? '' : `level ${v.level} %`, v.minutes ? `for ${v.minutes} min` : '', v.hold ? 'until changed' : '']
  return `${nameOf(kind, items(kind).find((i) => i.number === v[kind]) ?? { number: Number(v[kind]) })}: ${done.filter(Boolean).join(', ')}`
}
</script>

<template>
  <p>
    <strong>{{ read('luminaires_on') }} of {{ read('luminaires') }}</strong> lights are on<template v-if="read('photocell')">, and the light sensor says {{ words(read('photocell')) }}</template>.
  </p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <form v-if="info?.writable" class="form" @submit.prevent="send">
    <label class="wide">What
      <select v-model="target">
        <template v-for="(title, kind) in TITLES" :key="kind">
          <optgroup v-if="items(kind).length" :label="`${title}s`">
            <option v-for="i in items(kind)" :key="i.number" :value="`${kind} ${i.number}`">{{ nameOf(kind, i) }}{{ i.pole && kind === 'light' ? `, pole ${i.pole}` : '' }}</option>
          </optgroup>
        </template>
      </select>
    </label>
    <label>Do <select v-model="form.action"><option v-for="(text, a) in ACTIONS" :key="a" :value="a">{{ text }}</option></select></label>
    <label v-if="dims">Level (%) <input v-model.number="form.level" type="number" min="0" max="100" :required="!form.action" placeholder="as it is" /></label>
    <label v-if="switches">How long
      <select v-model="form.last">
        <option value="next">Until the next scheduled change</option>
        <option value="minutes">For some minutes</option>
        <option value="hold">Until someone changes it</option>
      </select>
    </label>
    <label v-if="switches && form.last === 'minutes'">Minutes <input v-model.number="form.minutes" type="number" min="1" max="1092" required /></label>
    <button type="submit" :disabled="busy || !target">Send</button>
  </form>
  <p v-else-if="info" class="hint">These lights can only be watched. To switch them from here, set writable for this device on the edge node.</p>
  <p v-else-if="loaded" class="hint">The edge node has not yet said what this controller switches.</p>
  <SentList :commands="commands" :what="what" />

  <h3>Faults</h3>
  <ul v-if="faults.length"><li v-for="f in faults" :key="f">{{ words(f) }}</li></ul>
  <p v-else class="hint">The controller reports none.</p>

  <template v-if="items('zone').length">
    <h3>Zones</h3>
    <table>
      <tbody>
        <tr v-for="z in items('zone')" :key="z.number">
          <td>{{ nameOf('zone', z) }}</td>
          <td>{{ SWITCH_MODES[String(read(`zone${z.number}.switch_mode`))] ?? words(read(`zone${z.number}.switch_mode`)) }}</td>
          <td>{{ show(`zone${z.number}.level`, '%') }}</td>
        </tr>
      </tbody>
    </table>
  </template>
  <template v-if="items('circuit').length">
    <h3>Circuits</h3>
    <table>
      <thead><tr><th>Circuit</th><th>Status</th><th>Power</th><th>Energy</th><th>Leakage</th></tr></thead>
      <tbody>
        <tr v-for="c in items('circuit')" :key="c.number">
          <td>{{ nameOf('circuit', c) }}</td>
          <td>{{ words(read(`circuit${c.number}.status`)) }}</td>
          <td>{{ show(`circuit${c.number}.power`, 'kW') }}</td>
          <td>{{ show(`circuit${c.number}.energy`, 'kWh') }}</td>
          <td>{{ show(`circuit${c.number}.leakage`, 'mA') }}</td>
        </tr>
      </tbody>
    </table>
  </template>
  <template v-if="lights.length">
    <h3>Lights</h3>
    <table>
      <thead><tr><th>Light</th><th>Pole</th><th>Zone</th><th>Level</th><th>Status</th></tr></thead>
      <tbody>
        <tr v-for="l in lights" :key="l.number">
          <td :title="l.location">{{ nameOf('light', l) }}</td>
          <td>{{ l.pole }}</td>
          <td>{{ zoneNames(l) }}</td>
          <td>{{ show(`light${l.number}.level`, '%') }}</td>
          <td>{{ words(read(`light${l.number}.status`)) }}</td>
        </tr>
      </tbody>
    </table>
  </template>
</template>
