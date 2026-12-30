<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type Device, type WorkLane, type WorkZone, type WorkZoneSpec } from '../api'
import { say } from '../dialogs'
import { fromInput, toInput } from '../incident'
import type { LatLon } from '../map'
import { DIRECTIONS, EFFECTS, LANE_STATUSES, LANE_TYPES, MOVES, WORK, wordFor } from '../work'
import { current, scope } from '../workspace'
import LabelsInput from './LabelsInput.vue'
import LaneStrip from './LaneStrip.vue'
import Modal from './Modal.vue'
import WorkZoneLine from './WorkZoneLine.vue'

// Plans a work zone, or changes one. What happened, such as that it began, is
// noted on its own page and not here.
const props = defineProps<{ zone?: WorkZone }>()
const emit = defineEmits<{ close: []; saved: [WorkZone] }>()
const ws = props.zone?.ownerWorkspace ?? current.value

const was = props.zone?.spec
const start = Math.ceil(Date.now() / 3600e3) * 3600e3
const form = ref({
  name: props.zone?.name ?? '',
  labels: { ...props.zone?.labels } as Record<string, string> | undefined,
  roads: (was?.roads ?? []).join(', '),
  direction: was?.direction ?? '',
  from: was?.from ?? '',
  to: was?.to ?? '',
  starts: toInput(was?.starts ?? start),
  ends: toInput(was?.ends ?? start + 8 * 3600e3),
  description: was?.description ?? '',
  impact: was?.impact ?? '',
  moves: was?.moves ?? '',
  work: [...(was?.work ?? [])],
  speed: was?.speedKph ? String(was.speedKph) : '',
  publish: was?.publish ?? false,
})
const line = ref<LatLon[]>((was?.path ?? []).map((p) => [...p] as LatLon))
const lanes = ref<WorkLane[]>((was?.lanes ?? []).map((l) => ({ ...l })))
const SETS: { name: string; lanes: WorkLane[] }[] = [
  { name: 'Right lane of two closed', lanes: [{ type: 'general', status: 'open' }, { type: 'general', status: 'closed' }, { type: 'shoulder', status: 'closed' }] },
  { name: 'Left lane of two closed', lanes: [{ type: 'general', status: 'closed' }, { type: 'general', status: 'open' }, { type: 'shoulder', status: 'open' }] },
  { name: 'Shoulder closed', lanes: [{ type: 'general', status: 'open' }, { type: 'general', status: 'open' }, { type: 'shoulder', status: 'closed' }] },
  { name: 'One lane, alternating', lanes: [{ type: 'general', status: 'alternating-flow' }] },
]
const add = () => lanes.value.push({ type: 'general', status: 'open' })

const devices = ref<Device[]>([])
const uses = ref<string[]>([...(was?.devices ?? [])])
const free = computed(() => devices.value.filter((d) => !uses.value.includes(d.id)))
const nameOfDevice = (id: string) => devices.value.find((d) => d.id === id)?.name ?? '…'
onMounted(async () => {
  const list = await api.listDevices().catch(() => [])
  // Those of the workspace and of the ones inside it.
  devices.value = list.filter((d) => d.access !== 'shared' && scope.value.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
  uses.value = uses.value.filter((id) => devices.value.some((d) => d.id === id))
})

const error = ref('')
const busy = ref(false)
async function save() {
  error.value = ''
  if (line.value.length < 2) return void (error.value = 'Draw the stretch of road on the map: click where it starts, and on along the road.')
  busy.value = true
  const f = form.value
  const spec: WorkZoneSpec = {
    description: f.description,
    roads: f.roads.split(',').map((r) => r.trim()).filter(Boolean),
    direction: f.direction || undefined,
    path: line.value,
    starts: fromInput(f.starts),
    ends: fromInput(f.ends),
    lanes: lanes.value,
    impact: f.impact || undefined,
    moves: f.moves || undefined,
    work: f.work,
    speedKph: Number(f.speed) || undefined,
    from: f.from,
    to: f.to,
    devices: uses.value,
    publish: f.publish,
  }
  const body = { name: f.name, labels: f.labels ?? {}, spec }
  try {
    const saved = props.zone ? await api.updateWorkZone(props.zone.id, body) : await api.createWorkZone(ws, body)
    say(props.zone ? 'Work zone saved' : 'Work zone planned')
    emit('saved', saved)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="across-agencies#plan-road-work" :title="zone ? `Change ${zone.name}` : 'New work zone'" wide v-model:error="error" @close="emit('close')">
    <form class="form work-form" @submit.prevent="save">
      <label class="full">Name <input v-model="form.name" required maxlength="200" placeholder="Bridge deck, exit 5 to 6" /></label>
      <label class="wide">Road <input v-model="form.roads" :required="form.publish" placeholder="Highway 102" /><span class="hint">Other names of it after a comma.</span></label>
      <label>Direction of travel <select v-model="form.direction"><option value="">Not said</option><option v-for="[k, t] in DIRECTIONS" :key="k" :value="k">{{ t }}</option></select></label>
      <label class="wide">From <input v-model="form.from" maxlength="200" placeholder="Exit 5" /></label>
      <label class="wide">To <input v-model="form.to" maxlength="200" placeholder="Exit 6" /></label>
      <label>Starts <input v-model="form.starts" type="datetime-local" required /></label>
      <label>Ends <input v-model="form.ends" type="datetime-local" required /></label>
      <label>Speed limit there, km/h <input v-model="form.speed" type="number" min="0" max="200" step="5" placeholder="as usual" /></label>

      <fieldset class="work-part">
        <legend>Where</legend>
        <p class="hint">Click along the road in the direction of travel. The green corner is where it starts.</p>
        <WorkZoneLine v-model="line" :workspace="ws" edit />
      </fieldset>

      <fieldset class="work-part">
        <legend>Lanes, from the left edge of the road</legend>
        <p v-if="!lanes.length" class="work-sets">
          <button v-for="s in SETS" :key="s.name" type="button" class="secondary small" @click="lanes = s.lanes.map((l) => ({ ...l }))">{{ s.name }}</button>
        </p>
        <LaneStrip v-else :lanes="lanes" />
        <div v-for="(l, i) in lanes" :key="i" class="work-lane">
          <span class="hint">{{ i + 1 }}</span>
          <select v-model="l.type" :aria-label="`Lane ${i + 1}, type`"><option v-for="[k, t] in LANE_TYPES" :key="k" :value="k">{{ t }}</option></select>
          <select v-model="l.status" :aria-label="`Lane ${i + 1}, status`"><option v-for="[k, t] in LANE_STATUSES" :key="k" :value="k">{{ t }}</option></select>
          <button type="button" class="link" :aria-label="`Remove lane ${i + 1}`" @click="lanes.splice(i, 1)">Remove</button>
        </div>
        <button v-if="lanes.length < 20" type="button" class="link" @click="add">Add a lane</button>
        <label>What it does to traffic
          <select v-model="form.impact"><option value="">What the lanes say</option><option v-for="[k, t] in EFFECTS" :key="k" :value="k">{{ t }}</option></select>
        </label>
      </fieldset>

      <fieldset class="work-part">
        <legend>Signs, arrow boards and cameras of it</legend>
        <p v-if="uses.length" class="work-devices">
          <span v-for="id in uses" :key="id" class="tag">{{ nameOfDevice(id) }} <button type="button" class="link" :aria-label="`Remove ${nameOfDevice(id)}`" @click="uses = uses.filter((x) => x !== id)">×</button></span>
        </p>
        <select value="" aria-label="Add a device" @change="((uses = [...uses, ($event.target as HTMLSelectElement).value]), (($event.target as HTMLSelectElement).value = ''))">
          <option value="" disabled>{{ free.length ? 'Add a device…' : 'No more devices' }}</option>
          <option v-for="d in free" :key="d.id" :value="d.id">{{ d.name }}</option>
        </select>
      </fieldset>

      <fieldset class="work-part">
        <legend>Kind of work</legend>
        <label v-for="[k, t] in WORK" :key="k" class="check"><input v-model="form.work" type="checkbox" :value="k" /> {{ t }}</label>
        <label>Does it move? <select v-model="form.moves"><option v-for="[k, t] in MOVES" :key="k" :value="k">{{ t }}</option></select></label>
      </fieldset>
      <label class="full">Description <textarea v-model="form.description" rows="2" maxlength="2000" placeholder="What drivers should know"></textarea></label>
      <label class="full">Labels <LabelsInput v-model="form.labels" placeholder="corridor=highway-102" /><span class="hint">Shares can go by labels.</span></label>
      <label class="check full"><input v-model="form.publish" type="checkbox" /> <span>Put it in the feed for others<span class="hint">, if this workspace publishes one. Its devices and labels are never in the feed.</span></span></label>
      <p v-if="zone && zone.state !== 'planned'" class="hint full">This one is {{ wordFor([['active', 'going on'], ['overdue', 'running late']], zone.state) }}. What drivers and partners see changes at once.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">{{ zone ? 'Save' : 'Plan it' }}</button>
      </div>
    </form>
  </Modal>
</template>
