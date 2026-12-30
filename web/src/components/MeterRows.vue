<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type BuildingFuel, type Device } from '../api'
import { meterRow, pickStream, type MeterRow } from '../building'

// The meters in a form: of a building, or of a tenant.
const props = defineProps<{ groups: { name: string; list: Device[] }[]; fuels: BuildingFuel[] }>()
const rows = defineModel<MeterRow[]>({ required: true })
const fuel = (id: string) => props.fuels.find((f) => f.id === id) ?? props.fuels[0]!

// The streams that a device has, to choose from.
const streams = ref<Record<string, string[]>>({})
watch(() => rows.value.map((x) => x.device).filter(Boolean).join(), async (ids) => {
  const missing = [...new Set(ids.split(','))].filter((id) => id && !streams.value[id])
  if (!missing.length) return
  const list = await api.latestMany({ devices: missing }).catch(() => [])
  const got = { ...streams.value }
  for (const id of missing) got[id] = Object.keys(list.find((r) => r.device.id === id)?.streams ?? {}).filter((k) => !k.startsWith('attr:')).sort()
  streams.value = got
  guess()
}, { immediate: true })
// guess fills in the stream that is meant most likely.
function guess() {
  for (const x of rows.value) {
    if (!x.device || x.stream) continue
    const all = streams.value[x.device] ?? []
    x.stream = pickStream(all, x.fuel === 'electricity' ? [/kwh|energy/i] : [/volume|total|energy|kwh/i])
    if (!x.stream && (x.stream = pickStream(all, [/^power/i]))) Object.assign(x, { now: true, unit: /_w$/i.test(x.stream) ? 'W' : 'kW' })
  }
}
function moved(x: MeterRow) {
  x.stream = ''
  guess()
}
function burns(m: MeterRow) {
  if (!m.now) m.unit = fuel(m.fuel).units[0]!.id
}
</script>

<template>
  <datalist v-for="(l, id) in streams" :id="`meter-streams-${id}`" :key="id"><option v-for="x in l" :key="x" :value="x" /></datalist>
  <div v-for="(x, i) in rows" :key="x.key" class="build-row">
    <label>Device <select v-model="x.device" required @change="moved(x)"><option value="" disabled>Choose</option><optgroup v-for="g in groups" :key="g.name" :label="g.name"><option v-for="d in g.list" :key="d.id" :value="d.id">{{ d.name }}</option></optgroup></select></label>
    <label>Counts <select v-model="x.fuel" @change="burns(x)"><option v-for="f in fuels" :key="f.id" :value="f.id">{{ f.name.toLowerCase() }}</option></select></label>
    <label>Stream <input v-model="x.stream" required :list="`meter-streams-${x.device}`" size="14" /></label>
    <label>It is <select v-model="x.now" @change="x.unit = x.now ? 'kW' : fuel(x.fuel).units[0]!.id"><option :value="false">a counter that goes up</option><option :value="true">the power at the moment</option></select></label>
    <label>in <select v-model="x.unit"><template v-if="x.now"><option>kW</option><option>W</option></template><template v-else><option v-for="u in fuel(x.fuel).units" :key="u.id">{{ u.id }}</option></template></select></label>
    <button type="button" class="link" @click="rows.splice(i, 1)">Remove</button>
  </div>
  <p><button type="button" class="link" @click="rows.push(meterRow())">Add meter</button></p>
</template>
