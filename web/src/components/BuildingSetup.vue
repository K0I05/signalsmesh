<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Building, type BuildingException, type BuildingOptions, type BuildingSettings, type Device } from '../api'
import { DAYS, KIND } from '../building'
import { say } from '../dialogs'
import { browserZone } from '../widgets/timerange'
import { scope } from '../workspace'
import Modal from './Modal.vue'

// A new building, or the settings of one.
const props = defineProps<{ workspace: string; building?: Building; options: BuildingOptions }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.building?.setup
type Num = number | ''
const FOOT = 0.09290304 // m² in ft²

const name = ref(props.building?.name ?? '')
const asset = ref('') // one that is there already, instead of a new one
const form = ref({
  enabled: s?.enabled ?? true, type: s?.type ?? 'office', area: (s?.area || '') as Num, feet: false, region: s?.region ?? '', tz: s?.tz ?? browserZone(), currency: s?.currency ?? 'CAD',
  before: s?.before ?? 60, after: s?.after ?? 30, heatTo: (s?.heatTo ?? '') as Num, coolTo: (s?.coolTo ?? '') as Num, second: !s?.alone,
})
let key = 0
const keyed = <T extends object>(x: T) => ({ ...x, key: ++key })
const hours = ref((s ? (s.hours ?? []) : [{ days: [1, 2, 3, 4, 5], from: '08:30', to: '16:30' }]).map((h) => keyed({ ...h, days: [...h.days] })))
const holidays = ref<string[]>([...(s?.holidays ?? [])])
const exceptions = ref((s?.exceptions ?? []).map((x) => keyed({ from: x.from, to: x.to, closed: !x.open, open: x.open ?? '09:00', till: x.till ?? '12:00', note: x.note ?? '' })))
const equipment = ref((s?.equipment ?? []).map((x) => keyed({ device: x.device, stream: x.stream, over: (x.over ?? 0) as Num, kind: x.kind, fuel: x.fuel ?? 'electricity', power: x.power ?? '', unit: x.unit ?? 'kW', rating: (x.rating || '') as Num })))
const meters = ref((s?.meters ?? []).map((x) => keyed({ device: x.device, stream: x.stream, fuel: x.fuel, unit: x.unit, now: x.now ?? false })))
const room = ref({ device: s?.room?.device ?? '', stream: s?.room?.stream ?? '' })
const outside = ref({ device: s?.outside?.device ?? '', stream: s?.outside?.stream ?? '' })
const tariffs = ref<Record<string, { price: Num; unit: string; carbon: Num }>>({})
for (const f of props.options.fuels) {
  const t = s?.tariffs?.[f.id]
  tariffs.value[f.id] = { price: t?.price ?? '', unit: t?.unit ?? f.units[0]!.id, carbon: t?.carbon ?? '' }
}

const fuel = (id: string) => props.options.fuels.find((f) => f.id === id) ?? props.options.fuels[0]!
const region = computed(() => props.options.regions.find((r) => r.id === form.value.region))
// Only what the building uses needs a price.
const bought = computed(() => props.options.fuels.filter((f) => [...meters.value, ...equipment.value].some((x) => x.device && x.fuel === f.id)))
// The holidays of another region, unless somebody chose some.
let given = s ? 'own' : ''
watch(() => form.value.region, () => {
  if (given === holidays.value.join()) {
    holidays.value = [...(region.value?.holidays ?? [])]
    given = holidays.value.join()
  }
})

const error = ref('')
const devices = ref<Device[]>([])
const assets = ref<Device[]>([])
const inside = ref(new Set<string>())
const byName = (a: Device, b: Device) => a.name.localeCompare(b.name, undefined, { numeric: true })
onMounted(async () => {
  try {
    devices.value = (await api.listDevices()).filter((d) => scope.value.has(d.ownerWorkspace)).sort(byName)
    if (!props.building) assets.value = (await api.assets()).filter((d) => d.ownerWorkspace === props.workspace && !['field', 'road-segment', 'winter-route', 'room'].includes(d.labels.kind ?? '')).sort(byName)
  } catch (e) {
    error.value = (e as Error).message
  }
})
// What the building contains, by its relationships, comes first in the lists.
watch(asset, async () => {
  const id = props.building?.id || asset.value
  inside.value = new Set(id ? await api.contents(id).catch(() => []) : [])
}, { immediate: true })
const groups = computed(() => {
  const mine = devices.value.filter((d) => inside.value.has(d.id))
  return mine.length ? [{ name: 'In this building', list: mine }, { name: 'Other devices', list: devices.value.filter((d) => !inside.value.has(d.id)) }] : [{ name: 'Devices', list: devices.value }]
})

// The streams that a device has, to choose from.
const streams = ref<Record<string, string[]>>({})
watch(() => [...equipment.value, ...meters.value, room.value, outside.value].map((x) => x.device).filter(Boolean).join(), async (ids) => {
  const missing = [...new Set(ids.split(','))].filter((id) => id && !streams.value[id])
  if (!missing.length) return
  const rows = await api.latestMany({ devices: missing }).catch(() => [])
  const got = { ...streams.value }
  for (const id of missing) got[id] = Object.keys(rows.find((r) => r.device.id === id)?.streams ?? {}).filter((k) => !k.startsWith('attr:')).sort()
  streams.value = got
  guess()
}, { immediate: true })
// guess fills in the stream that is meant most likely.
const pick = (device: string, like: RegExp[]) => {
  const all = streams.value[device] ?? []
  for (const r of like) {
    const hit = all.find((x) => r.test(x))
    if (hit) return hit
  }
  return ''
}
function guess() {
  for (const x of equipment.value) {
    if (!x.device || x.stream) continue
    x.stream = pick(x.device, [/^(running|is_running|on|state|status)$/i, /run/i, /power|input/i])
    x.power ||= pick(x.device, [/^power(_kw)?$/i, /^input$/i])
    if (!x.power && (x.power = pick(x.device, [/^power_w$/i]))) x.unit = 'W'
  }
  for (const x of meters.value) {
    if (!x.device || x.stream) continue
    x.stream = pick(x.device, x.fuel === 'electricity' ? [/kwh|energy/i] : [/volume|total|energy|kwh/i])
    if (!x.stream && (x.stream = pick(x.device, [/^power/i]))) Object.assign(x, { now: true, unit: /_w$/i.test(x.stream) ? 'W' : 'kW' })
  }
  for (const x of [room.value, outside.value]) if (x.device && !x.stream) x.stream = pick(x.device, [/^(air_)?temperature$/i, /temp|dry_?bulb/i])
}
function moved(x: { device: string; stream: string; power?: string }) {
  x.stream = ''
  if ('power' in x) x.power = ''
  guess()
}
function burns(m: { fuel: string; unit: string; now: boolean }) {
  if (!m.now) m.unit = fuel(m.fuel).units[0]!.id
}
const toggle = (days: number[], d: number) => (days.includes(d) ? days.splice(days.indexOf(d), 1) : days.push(d))

const busy = ref(false)
let made = props.building?.id ?? '' // so that a second try does not add another one
const num = (v: Num) => (v === '' ? undefined : v)
const point = (p: { device: string; stream: string }) => (p.device ? { device: p.device, stream: p.stream.trim() } : undefined)
async function save() {
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    if (hours.value.some((h) => !h.days.length)) throw new Error('Choose the days of each line of opening hours.')
    const setup: BuildingSettings = {
      enabled: f.enabled, type: f.type, area: f.area === '' ? undefined : f.feet ? Math.round(f.area * FOOT) : f.area, region: f.region || undefined, tz: f.tz.trim(), currency: f.currency.trim().toUpperCase(),
      hours: hours.value.map((h) => ({ days: [...h.days].sort(), from: h.from, to: h.to })), holidays: holidays.value,
      exceptions: exceptions.value.map((x): BuildingException => ({ from: x.from, to: x.to || x.from, ...(x.closed ? {} : { open: x.open, till: x.till }), note: x.note.trim() || undefined })),
      before: f.before, after: f.after, alone: !f.second || undefined,
      equipment: equipment.value.map((x) => ({ device: x.device, stream: x.stream.trim(), over: num(x.over) || undefined, kind: x.kind, fuel: x.fuel, ...(x.power ? { power: x.power, unit: x.unit } : { rating: num(x.rating) }) })),
      room: point(room.value), heatTo: room.value.device ? num(f.heatTo) : undefined, coolTo: room.value.device ? num(f.coolTo) : undefined, outside: point(outside.value),
      meters: meters.value.map((x) => ({ device: x.device, stream: x.stream.trim(), fuel: x.fuel, unit: x.unit, now: x.now || undefined })),
      tariffs: Object.fromEntries(Object.entries(tariffs.value).filter(([, t]) => t.price !== '' || t.carbon !== '').map(([id, t]) => [id, { price: num(t.price), unit: t.unit, carbon: num(t.carbon) }])),
    }
    if (!made) {
      const old = assets.value.find((a) => a.id === asset.value)
      if (old) {
        if (old.labels.kind !== 'building') await api.updateDevice(old.id, { labels: { ...old.labels, kind: 'building' } })
        made = old.id
      } else made = (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'building' } })).id
    }
    await api.putAttributes(made, 'server', { building: setup })
    say(f.enabled ? 'Saved. Its past is worked out again, which takes a few minutes.' : 'Saved. This building is not watched.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="buildings#add-a-building" v-model:error="error" :title="building ? `${building.name}: settings` : 'Add a building'" wide @close="emit('close')">
    <datalist v-for="(l, id) in streams" :id="`streams-${id}`" :key="id"><option v-for="x in l" :key="x" :value="x" /></datalist>
    <form class="form build-form" @submit.prevent="save">
      <template v-if="!building">
        <label v-if="assets.length">Which <select v-model="asset"><option value="">A new one</option><option v-for="a in assets" :key="a.id" :value="a.id">{{ a.name }}</option></select></label>
        <label v-if="!asset">Name <input v-model="name" required maxlength="200" placeholder="Town hall" /></label>
      </template>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Watch this building</label>
      <label>Kind <select v-model="form.type"><option v-for="t in options.types" :key="t.id" :value="t.id">{{ t.name }}</option></select></label>
      <label>Floor area of all floors <span class="build-unit"><input v-model.number="form.area" type="number" min="0" step="any" placeholder="2400" /> <select v-model="form.feet" aria-label="Unit of the floor area"><option :value="false">m²</option><option :value="true">ft²</option></select></span></label>
      <label>Region, for its holidays and electricity <select v-model="form.region"><option v-for="r in options.regions" :key="r.id" :value="r.id">{{ r.name }}</option></select></label>

      <fieldset class="work-part">
        <legend>Opening hours</legend>
        <div v-for="(h, i) in hours" :key="h.key" class="build-row">
          <span class="build-days"><button v-for="(d, j) in DAYS" :key="d" type="button" :aria-pressed="h.days.includes(j + 1)" :title="d" @click="toggle(h.days, j + 1)">{{ d.slice(0, 3) }}</button></span>
          <label>From <input v-model="h.from" required pattern="([01]\d|2[0-3]):[0-5]\d" size="5" placeholder="08:30" /></label>
          <label>To <input v-model="h.to" required pattern="([01]\d|2[0-3]):[0-5]\d|24:00" size="5" placeholder="16:30" /></label>
          <button type="button" class="link" @click="hours.splice(i, 1)">Remove</button>
        </div>
        <p><button type="button" class="link" @click="hours.push(keyed({ days: [6], from: '10:00', to: '16:00' }))">Add hours</button></p>
        <p class="hint">24-hour clock, times of the building. Hours that end earlier than they begin go on until the next morning.</p>
        <label>Equipment may run before opening (min) <input v-model.number="form.before" type="number" min="0" max="720" required /></label>
        <label>And after closing (min) <input v-model.number="form.after" type="number" min="0" max="720" required /></label>
      </fieldset>

      <fieldset class="work-part">
        <legend>Closed on holidays</legend>
        <div class="build-holidays"><label v-for="h in options.holidays" :key="h.id" class="check"><input v-model="holidays" type="checkbox" :value="h.id" /> {{ h.name }}</label></div>
      </fieldset>

      <fieldset class="work-part">
        <legend>Other days with their own hours</legend>
        <div v-for="(x, i) in exceptions" :key="x.key" class="build-row">
          <label>From <input v-model="x.from" type="date" required /></label>
          <label>To <input v-model="x.to" type="date" :min="x.from" /></label>
          <label>The building is <select v-model="x.closed"><option :value="true">closed</option><option :value="false">open</option></select></label>
          <template v-if="!x.closed">
            <label>From <input v-model="x.open" required pattern="([01]\d|2[0-3]):[0-5]\d" size="5" /></label>
            <label>To <input v-model="x.till" required pattern="([01]\d|2[0-3]):[0-5]\d|24:00" size="5" /></label>
          </template>
          <label>Why <input v-model="x.note" maxlength="200" placeholder="Election day" /></label>
          <button type="button" class="link" @click="exceptions.splice(i, 1)">Remove</button>
        </div>
        <p><button type="button" class="link" @click="exceptions.push(keyed({ from: '', to: '', closed: true, open: '09:00', till: '12:00', note: '' }))">Add days</button></p>
      </fieldset>

      <fieldset class="work-part">
        <legend>Equipment that should rest while it is closed</legend>
        <p v-if="!equipment.length" class="hint">Heating, ventilation, lights. Leave out what has to run all the time, like the ice plant of an arena.</p>
        <div v-for="(x, i) in equipment" :key="x.key" class="build-row">
          <label>Device <select v-model="x.device" required @change="moved(x)"><option value="" disabled>Choose</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
          <label>Does <select v-model="x.kind"><option v-for="k in options.kinds" :key="k" :value="k">{{ (KIND[k] ?? k).toLowerCase() }}</option></select></label>
          <label>It runs while <input v-model="x.stream" required :list="`streams-${x.device}`" size="14" placeholder="running" /></label>
          <label>is more than <input v-model.number="x.over" type="number" step="any" style="width: 80px" /></label>
          <label>Uses <select v-model="x.fuel"><option v-for="f in options.fuels" :key="f.id" :value="f.id">{{ f.name.toLowerCase() }}</option></select></label>
          <label>How much, from <input v-model="x.power" :list="`streams-${x.device}`" size="14" placeholder="not measured" /></label>
          <label v-if="x.power">in <select v-model="x.unit"><option>kW</option><option>W</option></select></label>
          <label v-else>or its rating (kW) <input v-model.number="x.rating" type="number" min="0" step="any" style="width: 90px" /></label>
          <button type="button" class="link" @click="equipment.splice(i, 1)">Remove</button>
        </div>
        <p><button type="button" class="link" @click="equipment.push(keyed({ device: '', stream: '', over: 0, kind: 'ventilation', fuel: 'electricity', power: '', unit: 'kW', rating: '' }))">Add equipment</button></p>
        <label>Temperature in a room <select v-model="room.device" @change="moved(room)"><option value="">Not measured</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
        <template v-if="room.device">
          <label>Stream <input v-model="room.stream" required :list="`streams-${room.device}`" size="14" /></label>
          <label>While closed, heat it to (°C) <input v-model.number="form.heatTo" type="number" min="0" max="30" step="any" placeholder="16" /></label>
          <label>and cool it to (°C) <input v-model.number="form.coolTo" type="number" min="10" max="45" step="any" placeholder="28" /></label>
        </template>
        <p class="hint">Heating that keeps the room from getting colder than that is not counted as lost.</p>
      </fieldset>

      <fieldset class="work-part">
        <legend>Meters</legend>
        <div v-for="(x, i) in meters" :key="x.key" class="build-row">
          <label>Device <select v-model="x.device" required @change="moved(x)"><option value="" disabled>Choose</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
          <label>Counts <select v-model="x.fuel" @change="burns(x)"><option v-for="f in options.fuels" :key="f.id" :value="f.id">{{ f.name.toLowerCase() }}</option></select></label>
          <label>Stream <input v-model="x.stream" required :list="`streams-${x.device}`" size="14" /></label>
          <label>It is <select v-model="x.now" @change="x.unit = x.now ? 'kW' : fuel(x.fuel).units[0]!.id"><option :value="false">a counter that goes up</option><option :value="true">the power at the moment</option></select></label>
          <label>in <select v-model="x.unit"><template v-if="x.now"><option>kW</option><option>W</option></template><template v-else><option v-for="u in fuel(x.fuel).units" :key="u.id">{{ u.id }}</option></template></select></label>
          <button type="button" class="link" @click="meters.splice(i, 1)">Remove</button>
        </div>
        <p><button type="button" class="link" @click="meters.push(keyed({ device: '', stream: '', fuel: 'electricity', unit: 'kWh', now: false }))">Add meter</button></p>
        <label>Temperature outside <select v-model="outside.device" @change="moved(outside)"><option value="">Not measured</option><option v-for="d in devices" :key="d.id" :value="d.id">{{ d.name }}</option></select></label>
        <label v-if="outside.device">Stream <input v-model="outside.stream" required :list="`streams-${outside.device}`" size="14" /></label>
        <p class="hint">Add only the meters where energy comes into the building, not those behind them. With the temperature outside, the server learns what the building usually uses in each weather.</p>
      </fieldset>

      <fieldset v-if="bought.length" class="work-part">
        <legend>What energy costs</legend>
        <div v-for="f in bought" :key="f.id" class="build-row">
          <label>{{ f.name }}, price <span class="build-unit"><input v-model.number="tariffs[f.id]!.price" type="number" min="0" step="any" style="width: 100px" /> <select v-model="tariffs[f.id]!.unit" :aria-label="`Unit of the price of ${f.name}`"><option v-for="u in f.units" :key="u.id" :value="u.id">per {{ u.id }}</option></select></span></label>
          <label>Carbon (kg CO₂e per kWh) <input v-model.number="tariffs[f.id]!.carbon" type="number" min="0" max="10" step="any" :placeholder="f.id === 'electricity' ? (region?.carbon ? String(region.carbon) : 'not known') : f.carbon ? f.carbon.toFixed(3) : 'not known'" /></label>
        </div>
        <label>Currency <input v-model="form.currency" required pattern="[A-Za-z]{3}" size="4" /></label>
        <p class="hint">Take the price for each unit from the bill, with taxes if you pay them. Leave out fees that stay the same whatever you use.</p>
      </fieldset>
      <label class="check wide"><input v-model="form.second" type="checkbox" /> Whoever asks for another temperature in a room needs somebody else to approve it</label>
      <label>Time zone <input v-model="form.tz" required /></label>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
