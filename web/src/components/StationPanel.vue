<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Attribute, type Command, type Point } from '../api'
import { confirm, say } from '../dialogs'
import { ago } from '../widgets/format'
import SentList from './SentList.vue'

// A road weather station (NTCIP 1204): the road, the weather, what is wrong
// with it, its sprayer and what it is made of. smedge reads it.
const props = defineProps<{ device: string; latest: Record<string, Point>; commands: Command[]; bump?: number; canEdit?: boolean }>()
const emit = defineEmits<{ sent: [] }>()

type Sensor = { location: string; surface: string; depth?: number }
type Station = {
  description: string; category: string; elevation?: number; road: Sensor[]; subsurface: Sensor[]
  equipment: string[]; sprayer: boolean; writable?: boolean
}
const info = ref<Station>()
watch(() => [props.device, props.bump], async () => {
  const list = await api.attributes(props.device).catch((): Attribute[] => [])
  info.value = list.find((a) => a.scope === 'client' && a.key === 'station')?.value as Station | undefined
}, { immediate: true })

// All readings of one round have the same time. One that is older comes from
// a sensor that has stopped giving it.
const at = computed(() => props.latest.fault_count?.ts)
const value = (s: string) => (props.latest[s]?.ts === at.value ? props.latest[s]?.value : undefined)
const yes = (s: string) => value(s) === true || value(s) === 1 // yes and no are stored as 1 and 0
const words = (v: unknown) => String(v).replaceAll('_', ' ')
function show(stream: string, unit = '', digits = 1) {
  const v = value(stream)
  if (v === undefined || v === null) return ''
  if (typeof v !== 'number') return words(v)
  return `${v.toLocaleString(undefined, { maximumFractionDigits: digits })}${unit && (unit === '%' || unit === '°' ? unit : ' ' + unit)}`
}

const wind = (speed: string, direction: string) => {
  const from = show(direction, '°', 0)
  return [show(speed, 'm/s'), from && `from ${from}`].filter(Boolean).join(' ')
}
// Only what the station gives is listed.
const listed = (rows: [string, string][]) => rows.filter(([, v]) => v)
const groups = computed(() => [
  { title: 'Weather', rows: listed([
    ['Air', show('temperature', '°C')],
    ['Lowest and highest in 24 hours', [show('temperature_min', '°C'), show('temperature_max', '°C')].filter(Boolean).join(' to ')],
    ['Dew point', show('dewpoint', '°C')],
    ['Humidity', show('humidity', '%')],
    ['Pressure', show('pressure', 'hPa')],
    ['Wind', wind('wind_avg_speed', 'wind_avg_direction')],
    ['Strongest gust', wind('wind_gust', 'wind_gust_direction')],
    ['Visibility', [show('visibility', 'm', 0), value('visibility_situation') !== 'unknown' && show('visibility_situation')].filter(Boolean).join(', ')],
    ['Sun', show('solar_radiation', 'W/m²')],
  ]) },
  { title: 'Rain and snow', rows: listed([
    ['Falling now', value('precipitation') !== undefined && !yes('precipitation') ? 'nothing' : [show('precipitation_type'), show('precipitation_rate', 'mm/h')].filter(Boolean).join(', ')],
    ['In the last hour', show('precipitation_1h', 'mm')],
    ['In 24 hours', show('precipitation_24h', 'mm')],
    ['Snow beside the road', show('snow_depth', 'cm')],
    ['Snow on the road', show('road_snow_depth', 'cm')],
    ['Water level', [show('water_level', 'cm'), show('water_level_warning', 'cm') && `warns at ${show('water_level_warning', 'cm')}`].filter(Boolean).join(', ')],
  ]) },
  { title: 'Air quality', rows: listed([
    ['PM2.5', show('pm25', 'µg/m³')], ['PM10', show('pm10', 'µg/m³')], ['CO', show('co', 'ppm')], ['CO₂', show('co2', 'ppm')],
    ['NO₂', show('no2', 'ppb')], ['O₃', show('o3', 'ppb')], ['SO₂', show('so2', 'ppb')],
  ]) },
  { title: 'Vehicle', rows: listed([
    ['Speed', show('vehicle_speed', 'km/h')], ['Heading', show('vehicle_bearing', '°')], ['Road friction', show('friction', '', 2)],
    ['Spreading', show('treatment_amount', 'kg per lane km')],
  ]) },
  { title: 'Cabinet', rows: listed([
    ['Door', value('door_open') === undefined ? '' : yes('door_open') ? 'open' : 'closed'],
    ['Line power', show('line_voltage', 'V')],
    ['Battery', show('battery', '%')],
  ]) },
].filter((g) => g.rows.length))

// The sensors the station describes, and any others that have readings.
function sensors(kind: 'pavement' | 'subsurface') {
  const known = (kind === 'pavement' ? info.value?.road : info.value?.subsurface) ?? []
  const seen = Object.keys(props.latest).map((s) => Number(new RegExp(`^${kind}(\\d+)\\.`).exec(s)?.[1] ?? 0))
  return Array.from({ length: Math.max(known.length, ...seen, 0) }, (_, i) => ({ n: i + 1, at: `${kind}${i + 1}.`, ...(known[i] ?? { location: '', surface: '' }) }))
}
const road = computed(() => sensors('pavement'))
const below = computed(() => sensors('subsurface'))
const frozen = (at: string) => yes(at + 'black_ice') || /^(ice|snow|slush|frost)/.test(String(value(at + 'condition') ?? '')) && !/watch/.test(String(value(at + 'condition')))
const condition = (at: string) => [show(at + 'condition'), yes(at + 'black_ice') && 'black ice', value(at + 'forecast') !== 'none' && show(at + 'forecast')].filter(Boolean).join(', ')
const faults = computed(() => String(props.latest.faults?.value ?? '').split('\n').filter(Boolean))

// ---- the sprayer ----
const MODES = { off: 'Off', manual: 'Manual', automatic: 'Automatic' }
const mode = computed(() => String(value('sprayer_mode') ?? ''))
const controls = computed(() => !!props.canEdit && !!info.value?.writable)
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
async function spray() {
  if (await confirm('Treat the road now?', { text: 'The sprayer puts de-icing chemical on the road, with whoever is on it.', action: 'Spray', danger: false }))
    await write('spray', true, 'Told the station to spray')
}
const what = (stream: string, v: unknown) => (stream === 'spray' ? 'Spray' : stream === 'sprayer_mode' ? `Sprayer to ${v}` : undefined)
</script>

<template>
  <p v-if="info" class="hint">{{ [info.description, info.category !== 'unknown' && info.category, info.elevation !== undefined && `${info.elevation} m above the sea`].filter(Boolean).join(' · ') }}</p>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="faults.length">
    <h3>Faults</h3>
    <ul><li v-for="f in faults" :key="f">{{ f }}</li></ul>
  </template>

  <template v-if="road.length">
    <h3>On the road</h3>
    <table class="road">
      <thead><tr><th>Sensor</th><th>Condition</th><th class="n">Surface</th><th class="n">Freezes at</th><th class="n">Water or ice</th></tr></thead>
      <tbody>
        <tr v-for="r in road" :key="r.n">
          <td>{{ r.location || `Sensor ${r.n}` }}<div v-if="r.surface && r.surface !== 'unknown'" class="hint">{{ r.surface }}</div></td>
          <td :class="{ error: frozen(r.at) }">{{ condition(r.at) }}<div v-if="show(r.at + 'friction')" class="hint">friction {{ show(r.at + 'friction', '', 2) }}</div></td>
          <td class="n">{{ show(r.at + 'surface_temperature', '°C') }}</td>
          <td class="n">{{ show(r.at + 'freeze_point', '°C') }}</td>
          <td class="n">{{ show(r.at + 'water_depth', 'mm') }}</td>
        </tr>
        <tr v-for="r in below" :key="'b' + r.n">
          <td>{{ r.location || `Below the road ${r.n}` }}<div v-if="r.depth !== undefined" class="hint">{{ r.depth }} cm deep</div></td>
          <td>{{ show(r.at + 'moisture', '% moist') }}</td>
          <td class="n">{{ show(r.at + 'temperature', '°C') }}</td>
          <td></td><td></td>
        </tr>
      </tbody>
    </table>
  </template>

  <template v-if="info?.sprayer || mode">
    <h3>Road sprayer</h3>
    <p>
      {{ yes('spraying') ? 'Spraying now.' : props.latest.last_sprayed ? `Last sprayed ${ago(String(props.latest.last_sprayed.value))}.` : 'It has not sprayed yet.' }}
      <template v-if="value('sprayings') !== undefined">Sprayed {{ show('sprayings') }} times in all.</template>
      <template v-if="!controls && mode"> Mode: {{ mode }}.</template>
    </p>
    <div v-if="controls" class="actions">
      <span class="segmented" role="group" aria-label="Sprayer mode">
        <button v-for="(label, m) in MODES" :key="m" type="button" :aria-pressed="mode === m" :disabled="busy" @click="mode !== m && write('sprayer_mode', m, `Asked for ${m}`)">{{ label }}</button>
      </span>
      <button type="button" :disabled="busy || mode === 'off'" @click="spray">Spray now</button>
    </div>
    <p v-else-if="info && !info.writable" class="hint">To control it from here, set <code>writable: true</code> for this station in smedge's configuration.</p>
    <SentList :commands="commands" :what="what" />
  </template>

  <template v-for="g in groups" :key="g.title">
    <h3>{{ g.title }}</h3>
    <table>
      <tbody><tr v-for="[k, v] in g.rows" :key="k"><td>{{ k }}</td><td class="n">{{ v }}</td></tr></tbody>
    </table>
  </template>

  <template v-if="info?.equipment.length">
    <h3>Equipment</h3>
    <ul><li v-for="(e, i) in info.equipment" :key="i">{{ e }}</li></ul>
  </template>
</template>

<style scoped>
.road td:first-child { min-width: 150px; }
.road td.n { white-space: nowrap; }
</style>
