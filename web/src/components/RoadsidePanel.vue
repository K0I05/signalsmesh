<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { fmt } from '../widgets/format'
import SentList from './SentList.vue'

// A roadside unit (NTCIP 1218), the radio that talks to vehicles: how it is,
// what it sends and hears, and switching it. smedge reads and commands it.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number }>()
const emit = defineEmits<{ sent: [] }>()

interface Info { id?: string; location?: string; firmware?: string; mib?: string; radios: { number: number; name?: string; type: string }[]; writable: boolean }
const info = ref<Info>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'rsu')?.value as Info | undefined
}, { immediate: true })

const read = (stream: string) => props.latest[stream]?.value
const show = (stream: string, unit = '') => (props.latest[stream] ? fmt(read(stream), { options: { unit } } as never) : '')
const words = (v: unknown) => String(v ?? '').replaceAll('_', ' ')
const faults = computed(() => String(read('faults') ?? '').split('\n').filter(Boolean))
const isOn = (n: number) => ['true', '1'].includes(String(read(`radio${n}.enabled`)))
const standby = computed(() => read('mode') === 'standby')

const facts = computed(() =>
  [
    ['Name', info.value?.id], ['Location', info.value?.location], ['Mode', words(read('mode'))], ['Status', words(read('status'))],
    ['C-V2X radio', words(read('pc5_status'))], ['Running for', show('uptime', 'h')], ['Temperature', show('temperature', '°C')],
    ['Time from', String(read('clock_source') ?? '').toUpperCase()], ['Satellites', show('satellites')], ['Off its place by', show('position_deviation', 'm')],
    ['Stored messages', props.latest.stored_messages ? `${read('stored_messages_on')} of ${read('stored_messages')} on` : ''],
    ['Certificates', props.latest.certificates_valid ? `${read('certificates_valid')} valid, the first ends in ${Number(read('certificate_hours')) >= 254 ? 'over 10 days' : `${read('certificate_hours')} h`}` : ''],
    ['Enrollment', words(read('enrollment'))], ['Firmware', info.value?.firmware], ['Follows', info.value?.mib],
  ].filter(([, v]) => v),
)

const KINDS: Record<string, string> = {
  bsm: 'Vehicle positions (BSM)', psm: 'Pedestrians and cyclists (PSM)', rtcm: 'GNSS corrections (RTCM)', spat_map: 'Signals and maps (SPaT, MAP)',
  tim: 'Traveler information (TIM)', wsa: 'Service announcements (WSA)', srm: 'Priority requests (SRM)', ssm: 'Answers to priority requests (SSM)', any: 'All kinds',
}
const messages = computed(() =>
  Object.keys(props.latest).sort().flatMap((s) => {
    const m = /^(sent|received)_(.+?)$/.exec(s)
    return m && !s.endsWith('_rate') ? [{ stream: s, way: m[1], kind: KINDS[m[2]!] ?? words(m[2]) }] : []
  }),
)

const error = ref('')
const busy = ref(false)
async function send(stream: string, value: unknown, ask: string, text: string, action: string) {
  if (!(await confirm(ask, { text, action }))) return
  error.value = ''
  busy.value = true
  try {
    await api.sendCommand(props.device, { name: 'write', params: { stream, value }, ttl: '10m' })
    say('Sent to the roadside unit')
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const setMode = () =>
  standby.value
    ? send('mode', 'operate', 'Put the unit in operation?', 'Its radios start to send to vehicles.', 'Operate')
    : send('mode', 'standby', 'Put the unit in standby?', 'Its radios go off, so vehicles get nothing from it.', 'Standby')
const setRadio = (n: number) =>
  send(`radio${n}.enabled`, !isOn(n), `Switch radio ${n} ${isOn(n) ? 'off' : 'on'}?`, isOn(n) ? 'Vehicles get nothing from it.' : 'It starts to send to vehicles.', isOn(n) ? 'Switch off' : 'Switch on')
const reboot = () => send('reboot', true, 'Reboot the unit?', 'It sends nothing until it has started again.', 'Reboot')
const what = (stream: string, value: unknown) =>
  stream === 'mode' ? `Mode: ${value}` : stream === 'reboot' ? 'Reboot' : /^radio\d+\.enabled$/.test(stream) ? `Radio ${parseInt(stream.slice(5))} ${value ? 'on' : 'off'}` : undefined
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <table>
    <tbody>
      <tr v-for="[k, v] in facts" :key="k"><th scope="row">{{ k }}</th><td>{{ v }}</td></tr>
    </tbody>
  </table>
  <p v-if="info?.writable" class="buttons">
    <button type="button" :disabled="busy || read('mode') === 'fault'" @click="setMode">{{ standby ? 'Put in operation' : 'Put in standby' }}</button>
    <button type="button" :disabled="busy" @click="reboot">Reboot</button>
  </p>
  <p v-else-if="info" class="hint">This unit can only be watched. To command it from here, set writable for this device on the edge node.</p>
  <SentList :commands="commands" :what="what" />

  <h3>Faults</h3>
  <ul v-if="faults.length"><li v-for="f in faults" :key="f">{{ f }}</li></ul>
  <p v-else class="hint">The unit reports none.</p>

  <template v-if="info?.radios.length">
    <h3>Radios</h3>
    <table>
      <thead><tr><th>Radio</th><th></th><th>Channel</th><th>Power</th><th></th></tr></thead>
      <tbody>
        <tr v-for="r in info.radios" :key="r.number">
          <td class="radio">{{ r.name || `Radio ${r.number} (${r.type})` }}</td>
          <td>{{ isOn(r.number) ? 'on' : 'off' }}</td>
          <td>{{ show(`radio${r.number}.channel`) }}</td>
          <td>{{ show(`radio${r.number}.power`, 'dBm') }}</td>
          <td class="actions"><button v-if="info.writable" type="button" class="small" :disabled="busy || standby" @click="setRadio(r.number)">Switch {{ isOn(r.number) ? 'off' : 'on' }}</button></td>
        </tr>
      </tbody>
    </table>
  </template>
  <template v-if="messages.length">
    <h3>Messages since it started</h3>
    <table>
      <thead><tr><th>Kind</th><th></th><th>Count</th><th>Per second</th></tr></thead>
      <tbody>
        <tr v-for="m in messages" :key="m.stream">
          <td>{{ m.kind }}</td>
          <td>{{ m.way }}</td>
          <td>{{ show(m.stream) }}</td>
          <td>{{ show(`${m.stream}_rate`) }}</td>
        </tr>
      </tbody>
    </table>
  </template>
</template>

<style scoped>
.buttons { display: flex; flex-wrap: wrap; gap: 8px }
.radio { min-width: 130px }
</style>
