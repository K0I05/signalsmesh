<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type AlarmPreview, type AlarmRule, type Device } from '../api'
import AlarmChart from './AlarmChart.vue'
import BlockRow from './BlockRow.vue'
import DeviceFields from './DeviceFields.vue'
import CallListChoice from '../components/CallListChoice.vue'
import { OPS, SEVERITIES, SILENT, tells, toAlarmSpec, type AlarmForm } from './alarm'
import { hasDevices, show, useStreams } from './streams'

// Builds an alarm rule and shows when it would have raised alarms.
const props = defineProps<{ workspace: string; initial: AlarmForm; rule: AlarmRule | null; devices: Device[]; names: Map<string, string> }>()
const emit = defineEmits<{ draft: [r: AlarmRule | null]; saved: []; cancel: [] }>()
const form = ref<AlarmForm>({ ...props.initial })
const { rows, looked, streams, found, sends } = useStreams(() => form.value)
type Block = 'devices' | 'reading' | 'limit' | 'tell'
const block = ref<Block>(!hasDevices(form.value) ? 'devices' : form.value.stream ? 'limit' : 'reading')
const error = ref('')
const saving = ref(false)

const missing = computed(() => {
  const f = form.value
  const out: Partial<Record<Block | 'name', string>> = {}
  if (!hasDevices(f)) out.devices = 'Choose devices'
  if (!f.stream) out.reading = 'Choose a stream'
  if (f.op === SILENT ? !f.for.trim() : f.value === '' || !Number.isFinite(Number(f.value))) out.limit = f.op === SILENT ? 'Say for how long' : 'Set a limit'
  if (!f.name.trim()) out.name = 'Give the rule a name'
  return out
})
const blocks = computed(() => {
  const f = form.value
  const to = tells(toAlarmSpec(f).notify)
  return [
    { id: 'devices' as Block, title: 'Devices', main: f.pick === 'one' ? (props.names.get(f.deviceId) ?? f.deviceId.slice(0, 8)) : f.labels + (f.except.trim() ? `, except ${f.except}` : ''), sub: found.value },
    { id: 'reading' as Block, title: 'Reading', main: f.stream, sub: sends(f.stream) },
    { id: 'limit' as Block, title: 'Raise when', main: f.op === SILENT ? 'silent' : `${OPS.find(([v]) => v === f.op)?.[1]} ${f.value}`, sub: f.for ? `for ${f.for}` : 'at once' },
    { id: 'tell' as Block, title: 'Tell', main: to.length ? to.join(', ') : 'Nobody', sub: `${f.severity} alarm`, idle: !to.length },
  ]
})

// ---- Preview ----
const hours = ref(24)
const preview = ref<AlarmPreview | null>(null)
const previewError = ref('')
const loading = ref(false)
const device = ref('')
const picked = ref(false) // once a person chose a device, keep showing it
// Without a limit yet, the readings are still worth seeing: use one that never holds.
const ready = computed(() => !missing.value.devices && !missing.value.reading)
const wanted = computed(() => {
  if (!ready.value) return ''
  const { notify: _, ...s } = toAlarmSpec(form.value)
  if (missing.value.limit) s.condition = { op: 'gt', value: 1e300 }
  return JSON.stringify([{ ...s, notify: {} }, hours.value])
})
let run = 0
let timer = 0
async function load() {
  const mine = ++run
  if (!wanted.value) {
    preview.value = null
    previewError.value = ''
    loading.value = false
    return
  }
  loading.value = true
  try {
    const [spec, h] = JSON.parse(wanted.value)
    const p = await api.previewAlarmRule(props.workspace, spec, h)
    if (mine !== run) return
    preview.value = p
    previewError.value = ''
    const shown = p.devices.find((d) => d.id === device.value)
    // Show a device that would have raised an alarm, unless someone chose another.
    if (!shown || (!picked.value && !shown.raised)) device.value = (p.devices.find((d) => d.raised) ?? shown ?? p.devices[0])?.id ?? ''
  } catch (e) {
    if (mine !== run) return
    preview.value = null
    previewError.value = (e as Error).message
  }
  loading.value = false
}
watch(wanted, () => {
  clearTimeout(timer)
  timer = window.setTimeout(load, 350)
}, { immediate: true })
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
const cut = computed(() => !!preview.value && new Date(preview.value.to).getTime() - new Date(preview.value.from).getTime() < hours.value * 3600e3 - 60e3)
const old = computed(() => !!preview.value && Date.now() - new Date(preview.value.to).getTime() > 600e3)

watch(form, () => {
  emit('draft', { id: props.rule?.id ?? 'draft', workspaceId: props.workspace, name: form.value.name, spec: toAlarmSpec(form.value, props.rule?.spec), enabled: props.rule?.enabled ?? true })
}, { immediate: true, deep: true })
onUnmounted(() => {
  clearTimeout(timer)
  run++
  emit('draft', null)
})

const firstMissing = computed(() => Object.values(missing.value)[0] ?? '')
async function save() {
  if (firstMissing.value || saving.value) return
  error.value = ''
  saving.value = true
  try {
    const body = { name: form.value.name, spec: toAlarmSpec(form.value, props.rule?.spec) }
    if (props.rule) await api.updateAlarmRule({ ...body, id: props.rule.id, enabled: props.rule.enabled })
    else await api.createAlarmRule(props.workspace, body)
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
  saving.value = false
}
</script>

<template>
  <form class="card builder alarm" novalidate @submit.prevent="save">
    <div class="builder-head">
      <input v-model="form.name" class="grow" aria-label="Name" placeholder="Name of the alarm rule, such as Freezer too warm" />
      <button type="submit" :disabled="!!firstMissing || saving">{{ rule ? 'Save changes' : 'Create alarm rule' }}</button>
      <button type="button" class="secondary" @click="emit('cancel')">Cancel</button>
    </div>
    <p v-if="error" class="error">{{ error }}</p>
    <BlockRow v-model="block" :blocks="blocks" :missing="missing" />
    <div class="block-fields form" role="tabpanel">
      <template v-if="block === 'devices'">
        <DeviceFields v-model="form" :devices="devices" :names="names" :rows="rows" :looked="looked" />
        <label v-if="form.pick === 'labels'" class="wide">Except those with labels <input v-model="form.except" placeholder="None, or labels such as storage=freezer" /></label>
        <label v-if="form.pick === 'labels'" class="check full"><input v-model="form.assets" type="checkbox" /> Also assets with these labels, such as stretches of road</label>
      </template>
      <template v-else-if="block === 'reading'">
        <label>Stream <input v-model="form.stream" placeholder="temperature" /></label>
        <div v-if="streams.length" class="full chips">
          <span class="hint">These devices send:</span>
          <button v-for="[s, v] in streams.slice(0, 60)" :key="s" type="button" class="chip" :class="{ on: s === form.stream }" @click="form.stream = s">{{ s }} <small>{{ show(v) }}</small></button>
        </div>
      </template>
      <template v-else-if="block === 'limit'">
        <label>When <select v-model="form.op"><option v-for="[v, l] in OPS" :key="v" :value="v">{{ l }}</option></select></label>
        <label v-if="form.op !== SILENT">Limit <input v-model="form.value" type="number" step="any" /></label>
        <label>For at least <input v-model="form.for" size="6" placeholder="at once" /></label>
        <p v-if="form.op === SILENT" class="hint full">Raised when nothing has come for that long, at least a minute. A device that never sent this does not count.</p>
        <p v-else class="hint full">You can also drag the limit line in the chart.</p>
      </template>
      <template v-else>
        <label>Severity <select v-model="form.severity"><option v-for="s in SEVERITIES" :key="s">{{ s }}</option></select></label>
        <CallListChoice v-model="form.callList" :workspace="workspace" />
        <label class="wide">Email to <input v-model="form.emails" placeholder="ops@example.com, oncall@example.com" /></label>
        <label class="wide">Webhook URL <input v-model="form.webhook" placeholder="https://hooks.example.com/alarms" /></label>
        <p class="hint full">Alarms always show on the Alarms page. To do more, such as send a command, start an automation from the alarm on the map.</p>
      </template>
    </div>

    <div class="builder-preview">
      <div class="preview-head">
        <strong>Preview</strong>
        <label class="inline">
          Look back
          <select v-model.number="hours"><option :value="24">24 hours</option><option :value="168">7 days</option><option :value="720">30 days</option></select>
        </label>
        <label v-if="preview && preview.devices.length > 1" class="inline">
          Device
          <select v-model="device" @change="picked = true"><option v-for="d in preview.devices" :key="d.id" :value="d.id">{{ d.name }}{{ d.raised ? ` (${d.raised})` : '' }}</option></select>
        </label>
        <span v-if="loading" class="hint" role="status">Working it out…</span>
      </div>
      <p v-if="previewError" class="error">{{ previewError }}</p>
      <p v-else-if="!ready" class="hint">Choose devices and a stream to see their readings here.</p>
      <template v-else-if="preview">
        <p v-if="!preview.sending" class="hint">{{ preview.matched ? `None of the ${preview.matched} devices has sent this stream yet.` : 'No device in this workspace has these labels yet.' }} You can still save the rule.</p>
        <template v-else>
          <p class="verdict">
            <template v-if="missing.limit">Set a limit to see when the alarm would be raised.</template>
            <template v-else-if="preview.raised">This rule would have raised <b>{{ preview.raised }} alarm{{ preview.raised === 1 ? '' : 's' }}</b> on {{ preview.alarmed }} of {{ preview.used }} device{{ preview.used === 1 ? '' : 's' }}.</template>
            <template v-else>This rule would have raised <b>no alarms</b> on {{ preview.used }} device{{ preview.used === 1 ? '' : 's' }}.</template>
          </p>
          <AlarmChart :preview="preview" :device="device" :stream="form.stream" :limit="missing.limit || form.op === SILENT ? null : Number(form.value)" :timezone="zone" :silence="form.op === SILENT" @limit="form.value = $event" />
          <p class="hint">
            <i class="key on" /> alarm on <i class="key wait" /> limit passed, but not raised yet or not for long enough.
            <template v-if="preview.used < preview.sending">Checked the first {{ preview.used }} of {{ preview.sending }} devices. </template>
            <template v-if="cut">There are many readings, so this looks back less far. </template>
            <template v-if="old">The last readings are from about {{ new Date(preview.to).toLocaleString() }}.</template>
          </p>
        </template>
      </template>
    </div>
    <p v-if="firstMissing" class="hint">Still needed: {{ Object.values(missing).join(', ').toLowerCase() }}.</p>
  </form>
</template>
