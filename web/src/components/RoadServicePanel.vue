<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type RoadPass, type ServedRoad } from '../api'
import { when } from '../composables'
import { download } from '../widgets/csv'
import { compass, kg, km, ago } from '../vehicles'
import FleetMap from './FleetMap.vue'
import Modal from './Modal.vue'

// The service record of one road.
const props = defineProps<{ road: ServedRoad; hours: number }>()
const emit = defineEmits<{ close: [] }>()
const days = ref(7)
const passes = ref<RoadPass[]>([])
const more = ref(false)
const loading = ref(true)
const error = ref('')
let run = 0
watch(
  [days, () => props.road.lastPass],
  async () => {
    const mine = ++run
    try {
      const now = new Date()
      const out = await api.roadPasses(props.road.road.id, new Date(now.getTime() - days.value * 864e5), now)
      if (mine !== run) return
      ;[passes.value, more.value, error.value] = [out.items, out.more, '']
    } catch (e) {
      if (mine === run) error.value = (e as Error).message
    }
    loading.value = false
  },
  { immediate: true },
)
// Which way each direction goes, from one end of the road to the other.
const way = computed(() => {
  const [a, b] = [props.road.path[0]!, props.road.path.at(-1)!]
  const deg = (Math.atan2((b[1] - a[1]) * Math.cos((a[0] * Math.PI) / 180), b[0] - a[0]) * 180) / Math.PI
  return { along: compass(deg), against: compass(deg + 180) }
})
const sides = computed(() => [
  { name: `Going ${way.value.along}`, ...props.road.service.along },
  ...(props.road.service.against ? [{ name: `Going ${way.value.against}`, ...props.road.service.against }] : []),
])
const share = (at: string | undefined, part: number) => (at ? ago(at) : part > 0 ? `only ${Math.max(1, Math.round(part * 100))} %` : 'not in 7 days')
const part = (list: [number, number][]) => list.reduce((s, [a, b]) => s + b - a, 0) / 1000
const save = () =>
  download(`${props.road.road.name} service`, [
    ['start', 'end', 'vehicle', 'direction', 'km', 'plowed km', 'treated km', 'material', 'kg', 'litres'],
    ...passes.value.map((p) => [p.start, p.end, p.vehicle ?? '', p.back ? way.value.against : way.value.along, p.metres / 1000, part(p.plowed), part(p.treated), p.material ?? '', p.kg ?? '', p.litres ?? '']),
  ])
</script>

<template>
  <Modal :title="road.road.name" side @close="emit('close')">
    <p class="hint">{{ km(road.service.length / 1000) }} km{{ road.oneWay ? ', one way' : '' }}</p>
    <FleetMap class="small-map" :roads="[road]" :hours="hours" @error="error = $event" />
    <table>
      <thead><tr><th>Direction</th><th>Plowed</th><th>Treated</th></tr></thead>
      <tbody>
        <tr v-for="s in sides" :key="s.name">
          <td>{{ s.name }}</td><td :title="when(s.plowedAt)">{{ share(s.plowedAt, s.plowedShare) }}</td><td :title="when(s.treatedAt)">{{ share(s.treatedAt, s.treatedShare) }}</td>
        </tr>
      </tbody>
    </table>
    <div class="section-head veh-passes">
      <h3>Passes</h3>
      <span class="toolbar">
        <button v-if="passes.length" type="button" class="link" @click="save">Download as CSV</button>
        <select v-model="days" aria-label="Period"><option :value="1">Last 24 hours</option><option :value="7">Last 7 days</option><option :value="31">Last 31 days</option></select>
      </span>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <p v-if="more" class="hint">Only the newest {{ passes.length }} are listed.</p>
    <table v-if="passes.length">
      <thead><tr><th>Time</th><th>Vehicle</th><th>Going</th><th class="n">Plowed</th><th class="n">Spread</th></tr></thead>
      <tbody>
        <tr v-for="p in passes" :key="p.vehicleId + p.start + p.back">
          <td>{{ when(p.end) }}</td><td>{{ p.vehicle ?? 'Not shown to you' }}</td><td>{{ p.back ? way.against : way.along }}</td>
          <td class="n">{{ part(p.plowed) ? `${km(part(p.plowed))} km` : '' }}</td>
          <td class="n">{{ part(p.treated) ? `${km(part(p.treated))} km` : '' }}<small v-if="p.kg || p.litres || p.material" class="sub">{{ [p.kg ? kg(p.kg) : '', p.litres ? `${Math.round(p.litres)} L` : '', p.material].filter(Boolean).join(' ') }}</small></td>
        </tr>
      </tbody>
    </table>
    <p v-else class="empty">{{ loading ? 'Loading…' : 'No vehicle drove along here in this time.' }}</p>
  </Modal>
</template>
