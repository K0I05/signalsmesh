<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, formatLabels, parseLabels, type Alarm, type Device, type Incident, type IncidentInput } from '../api'
import { say } from '../dialogs'
import { KINDS, SEVERITIES, fromAlarm, fromInput, kindName, toInput } from '../incident'
import { current, hasRole, scope } from '../workspace'
import Modal from './Modal.vue'

// Opens an incident, from an alarm too, or corrects the details of one.
const props = defineProps<{ incident?: Incident; alarm?: Alarm }>()
const emit = defineEmits<{ close: []; saved: [Incident] }>()

const i = props.incident
const form = ref({
  title: i?.title ?? props.alarm?.ruleName ?? '',
  kind: i?.kind ?? (props.alarm ? fromAlarm(props.alarm) : 'crash'),
  severity: i?.severity ?? ('minor' as Incident['severity']),
  location: i?.location ?? props.alarm?.resourceName ?? '',
  lanes: i?.lanes ?? '',
  labels: formatLabels(i?.labels),
  resourceId: '',
  startedAt: toInput(i?.startedAt ?? props.alarm?.raisedAt),
})
const startedWas = form.value.startedAt
const kinds = computed(() => (KINDS.some(([k]) => k === form.value.kind) ? KINDS : [...KINDS, [form.value.kind, kindName(form.value.kind)]]))

const places = ref<Device[]>([])
const byKind = computed(() =>
  (['asset', 'device'] as const).map((k) => ({ k, list: places.value.filter((p) => p.kind === k) })).filter((g) => g.list.length),
)
onMounted(async () => {
  if (i || props.alarm) return
  const [a, d] = await Promise.all([api.assets().catch(() => []), api.listDevices().catch(() => [])])
  places.value = [...a, ...d].filter((r) => scope.value.has(r.ownerWorkspace)).sort((x, y) => x.name.localeCompare(y.name))
})

const error = ref('')
const busy = ref(false)
async function save() {
  error.value = ''
  busy.value = true
  const f = form.value
  const input: IncidentInput = { title: f.title, kind: f.kind, severity: f.severity, lanes: f.lanes }
  // The server knows the time to the second, this field only to the minute.
  if (f.startedAt !== startedWas) input.startedAt = fromInput(f.startedAt)
  if (i || f.location.trim()) input.location = f.location
  if (i) input.labels = parseLabels(f.labels)
  try {
    let saved: Incident
    if (i) saved = await api.updateIncident(i.id, input)
    else {
      // An alarm of a workspace inside this one is dealt with there.
      const ws = props.alarm && hasRole(props.alarm.workspaceId, 'editor') ? props.alarm.workspaceId : current.value
      saved = await api.openIncident(ws, { ...input, alarmId: props.alarm?.id, resourceId: f.resourceId || undefined })
      say(`Incident ${saved.number} opened`)
    }
    emit('saved', saved)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="highway-corridor#work-on-an-incident" :title="i ? 'Correct the details' : 'New incident'" wide v-model:error="error" @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label class="full">What happened <input v-model="form.title" required maxlength="200" placeholder="Two cars, one on its side" /></label>
      <label>Kind <select v-model="form.kind"><option v-for="[k, t] in kinds" :key="k" :value="k">{{ t }}</option></select></label>
      <label>Severity <select v-model="form.severity"><option v-for="[k, t] in SEVERITIES" :key="k" :value="k">{{ t }}</option></select></label>
      <label>First known at <input v-model="form.startedAt" type="datetime-local" required /></label>
      <label v-if="!i && !alarm" class="full">
        Where
        <select v-model="form.resourceId">
          <option value="">Somewhere else</option>
          <optgroup v-for="g in byKind" :key="g.k" :label="g.k === 'asset' ? 'Places and road segments' : 'Devices'">
            <option v-for="p in g.list" :key="p.id" :value="p.id">{{ p.name }}</option>
          </optgroup>
        </select>
        <span class="hint">The nearest device or stretch of road. Response plans use its labels to find the signs, signals and cameras around it.</span>
      </label>
      <label class="wide">Location in words <input v-model="form.location" maxlength="300" placeholder="Eastbound, before exit 4" /></label>
      <label class="wide">Lanes <input v-model="form.lanes" maxlength="200" placeholder="Left lane closed" /><span class="hint">Short: plans may put it on the signs.</span></label>
      <label v-if="i" class="full">Labels <input v-model="form.labels" placeholder="corridor=highway-102" /><span class="hint">Response plans find the devices around it by these.</span></label>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">{{ i ? 'Save' : 'Open incident' }}</button>
      </div>
    </form>
  </Modal>
</template>
