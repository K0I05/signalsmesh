<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, parseLabels, formatLabels, type Device, type SystemDesign, type SystemDetail, type SystemPart, type SystemSpec, type SystemTemplate } from '../api'
import { matches } from '../reader'
import { say } from '../dialogs'
import { current, hasRole, scope, tree, workspaces } from '../workspace'
import DesignEditor from './DesignEditor.vue'
import LabelsInput from './LabelsInput.vue'
import Modal from './Modal.vue'

// Adds a system, or changes one.
const props = defineProps<{ system?: SystemDetail }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const error = ref('')
const old = props.system
const editable = computed(() => tree.value.filter((t) => scope.value.has(t.ws.id) && hasRole(t.ws.id, 'editor')))
const ws = ref(old?.ownerWorkspace ?? (hasRole(current.value, 'editor') ? current.value : (editable.value[0]?.ws.id ?? '')))
const name = ref(old?.name ?? '')
const labels = ref(formatLabels(old?.labels ?? {}))
const templates = ref<SystemTemplate[]>([])
const template = ref(old ? (old.templateId ?? '') : '')
const design = ref<SystemDesign>(JSON.parse(JSON.stringify(old?.spec?.design ?? { type: '', parts: [{ key: 'new_1', name: '' }] })))
const how = ref<'site' | 'whole' | 'hand'>(!old ? 'hand' : old.spec?.site && Object.keys(old.spec.site).length ? 'site' : old.spec?.whole ? 'whole' : 'hand')
const site = ref<Record<string, string> | undefined>(old?.spec?.site)
const members = ref<Record<string, string[]>>(JSON.parse(JSON.stringify(old?.spec?.members ?? {})))
const place = ref({ lat: old?.spec?.position?.[0] ?? ('' as number | ''), lon: old?.spec?.position?.[1] ?? ('' as number | '') })

const things = ref<Device[]>([])
onMounted(async () => {
  const [d, a] = await Promise.all([api.listDevices().catch(() => []), api.assets().catch(() => [])])
  things.value = [...d, ...a]
})
watch(ws, async (id) => {
  templates.value = await api.systemTemplates(id).catch(() => [])
  if (!old && !templates.value.some((t) => t.id === template.value)) template.value = templates.value[0]?.id ?? ''
}, { immediate: true })

// The system's workspace and those inside it.
const inside = computed(() => {
  const ids = new Set([ws.value])
  for (const { ws: w } of tree.value) if (w.parentId && ids.has(w.parentId)) ids.add(w.id)
  return ids
})
const usable = computed(() => things.value.filter((t) => inside.value.has(t.ownerWorkspace)))
const parts = computed<SystemPart[]>(() => (template.value ? (templates.value.find((t) => t.id === template.value)?.design.parts ?? old?.design?.parts ?? []) : design.value.parts))
const nameOfThing = (id: string) => things.value.find((t) => t.id === id)?.name ?? '…'
const fits = (p: SystemPart) => {
  const mine = members.value[p.key] ?? []
  const free = usable.value.filter((t) => !mine.includes(t.id))
  const labelled = Object.keys(p.labels ?? {}).length ? free.filter((t) => matches(t.labels, p.labels!)) : []
  return { labelled, others: free.filter((t) => !labelled.includes(t)) }
}
function add(p: SystemPart, id: string) {
  if (id) members.value[p.key] = [...(members.value[p.key] ?? []), id]
}
const drop = (p: SystemPart, id: string) => (members.value[p.key] = members.value[p.key]!.filter((x) => x !== id))
// How many the labels find, so a typing mistake shows at once.
const found = computed(() => {
  if (how.value === 'hand') return 0
  const here = how.value === 'whole' ? usable.value : Object.keys(site.value ?? {}).length ? usable.value.filter((t) => matches(t.labels, site.value!)) : []
  return here.filter((t) => parts.value.some((p) => !Object.keys(p.labels ?? {}).length || matches(t.labels, p.labels!))).length
})

async function save() {
  error.value = ''
  const spec: SystemSpec = { members: Object.fromEntries(Object.entries(members.value).filter(([k, v]) => v.length && parts.value.some((p) => p.key === k))) }
  if (!template.value) spec.design = design.value
  if (how.value === 'site') spec.site = site.value ?? {}
  if (how.value === 'whole') spec.whole = true
  if (place.value.lat !== '' && place.value.lon !== '') spec.position = [place.value.lat, place.value.lon]
  const input = { workspaceId: ws.value, name: name.value, labels: parseLabels(labels.value), templateId: template.value || undefined, spec }
  try {
    const y = old ? await api.updateSystem(old.id, input) : await api.createSystem(input)
    say(old ? 'System saved' : 'System added')
    emit('saved', y.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <Modal help="systems#set-up-systems" :title="old ? `Edit ${old.name}` : 'Add a system'" v-model:error="error" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label class="grow">Name <input v-model="name" required maxlength="200" placeholder="Kestrel Flats wind warning" autofocus /></label>
      <label v-if="!old && editable.length > 1">Workspace
        <select v-model="ws"><option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ '\u00a0\u00a0\u00a0'.repeat(t.depth) }}{{ t.ws.name }}</option></select>
      </label>
      <label class="full">Template
        <select v-model="template">
          <option v-for="t in templates" :key="t.id" :value="t.id">{{ t.name }}</option>
          <option value="">None: describe it here</option>
        </select>
        <span v-if="template" class="hint">Its parts, state and limits come from the template, also when that changes.</span>
      </label>
      <DesignEditor v-if="!template" v-model="design" />

      <h3 class="full">Equipment</h3>
      <fieldset class="choices full">
        <label><input v-model="how" type="radio" value="hand" /><span><strong>Pick it</strong><small>One by one, below</small></span></label>
        <label><input v-model="how" type="radio" value="site" /><span><strong>By a shared label</strong><small>What gets the label later joins by itself</small></span></label>
        <label><input v-model="how" type="radio" value="whole" /><span><strong>The whole workspace</strong><small>All that has the labels of a part</small></span></label>
      </fieldset>
      <label v-if="how === 'site'" class="full">Label that all its equipment has <LabelsInput v-model="site" required placeholder="site=km-12" /></label>
      <p v-if="how !== 'hand'" class="hint full">Finds {{ found }} device{{ found === 1 ? '' : 's' }} and assets. {{ parts.length ? 'You can add others by hand.' : '' }}</p>
      <component :is="how === 'hand' ? 'div' : 'details'" class="full members">
        <summary v-if="how !== 'hand'">Add others by hand</summary>
        <div v-for="p in parts" :key="p.key" class="member-part">
          <strong>{{ p.name || 'New part' }}</strong>
          <span v-for="id in members[p.key] ?? []" :key="id" class="tag">{{ nameOfThing(id) }} <button type="button" class="link" :aria-label="`Take out ${nameOfThing(id)}`" @click="drop(p, id)">×</button></span>
          <select :aria-label="`Add to ${p.name}`" value="" @change="(add(p, ($event.target as HTMLSelectElement).value), (($event.target as HTMLSelectElement).value = ''))">
            <option value="">Add…</option>
            <optgroup v-if="fits(p).labelled.length" label="With the labels of this part"><option v-for="t in fits(p).labelled" :key="t.id" :value="t.id">{{ t.name }}</option></optgroup>
            <optgroup label="Others"><option v-for="t in fits(p).others.slice(0, 2000)" :key="t.id" :value="t.id">{{ t.name }}{{ t.kind === 'asset' ? ' (asset)' : '' }}</option></optgroup>
          </select>
        </div>
      </component>

      <h3 class="full">On the map</h3>
      <label>Latitude <input v-model.number="place.lat" type="number" step="any" min="-90" max="90" :required="place.lon !== ''" /></label>
      <label>Longitude <input v-model.number="place.lon" type="number" step="any" min="-180" max="180" :required="place.lat !== ''" /></label>
      <p class="hint full">Leave these empty to put it in the middle of its equipment.</p>
      <label class="full">Labels of the system <input v-model="labels" placeholder="region=west" /><span class="hint">For filters and sharing. Labels that all its equipment has count too in filters.</span></label>
      <div class="modal-foot"><button type="button" class="secondary" @click="emit('close')">Cancel</button><button type="submit" :disabled="!workspaces.length">{{ old ? 'Save' : 'Add system' }}</button></div>
    </form>
  </Modal>
</template>
