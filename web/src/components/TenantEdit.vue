<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type BuildingFuel, type Device, type Tenant } from '../api'
import { FOOT, inBuilding, meterRow, metersOf } from '../building'
import { confirm, say } from '../dialogs'
import { tree, workspaces } from '../workspace'
import MeterRows from './MeterRows.vue'
import Modal from './Modal.vue'
import WorkspacePicker from './WorkspacePicker.vue'

// A tenant of a building: where, how long, which meters, and who sees it.
const props = defineProps<{ building: string; workspace: string; tenant?: Tenant; fuels: BuildingFuel[] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const t = props.tenant
const form = ref({ name: t?.name ?? '', place: t?.place ?? '', area: (t?.area || '') as number | '', feet: false, starts: t?.starts ?? '', ends: t?.ends ?? '' })
const meters = ref((t?.meters ?? []).map(meterRow))
const seen = ref<'none' | 'same' | 'pick'>(t?.workspaceId ? 'same' : 'none')
const theirs = ref('')

const error = ref('')
const devices = ref<Device[]>([])
const inside = ref(new Set<string>())
onMounted(async () => {
  try {
    const [all, has] = await Promise.all([api.listDevices(), api.contents(props.building).catch(() => [])])
    // Only devices of the building's workspace, or of one inside it.
    const own = new Set([props.workspace])
    for (const { ws } of tree.value) if (ws.parentId && own.has(ws.parentId)) own.add(ws.id)
    devices.value = all.filter((d) => own.has(d.ownerWorkspace)).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }))
    inside.value = new Set(has)
  } catch (e) {
    error.value = (e as Error).message
  }
})
const groups = computed(() => inBuilding(devices.value, inside.value))

const busy = ref(false)
async function save() {
  error.value = ''
  if (seen.value === 'pick' && !theirs.value) return void (error.value = 'Choose the workspace of the tenant.')
  busy.value = true
  try {
    const f = form.value
    await api.saveTenant(props.building, t?.id ?? '', {
      name: f.name.trim(), place: f.place.trim() || undefined, area: f.area === '' ? undefined : f.feet ? Math.round(f.area * FOOT) : f.area, starts: f.starts, ends: f.ends || undefined,
      meters: metersOf(meters.value), workspaceId: seen.value === 'same' ? t!.workspaceId : seen.value === 'pick' ? theirs.value : undefined,
    })
    say('Saved. The past is worked out again, which takes a few minutes.')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function remove() {
  if (!(await confirm(`Remove ${t!.name}?`, { text: 'Its days go too. If it moved out, enter its last day instead: then its figures stay.', action: 'Remove' }))) return
  try {
    await api.deleteTenant(props.building, t!.id)
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <Modal help="buildings#tenants" v-model:error="error" :title="t ? t.name : 'Add a tenant'" wide @close="emit('close')">
    <form class="form build-form" @submit.prevent="save">
      <label>Name <input v-model="form.name" required maxlength="200" placeholder="The law office" /></label>
      <label>Where <input v-model="form.place" maxlength="200" placeholder="Floors 5 and 6" /></label>
      <label>Floor area <span class="build-unit"><input v-model.number="form.area" type="number" min="0" step="any" placeholder="800" /> <select v-model="form.feet" aria-label="Unit of the floor area"><option :value="false">m²</option><option :value="true">ft²</option></select></span></label>
      <label>First day <input v-model="form.starts" type="date" required /></label>
      <label>Last day, if it is known <input v-model="form.ends" type="date" :min="form.starts" /></label>
      <fieldset class="work-part">
        <legend>Its own meters</legend>
        <MeterRows v-model="meters" :groups="groups" :fuels="fuels" />
        <p class="hint">Only meters that count nothing but this tenant. On its first and last day it gets the whole day. A meter can go to the next tenant from the day after.</p>
      </fieldset>
      <fieldset class="work-part">
        <legend>Who sees its page</legend>
        <label>Besides the people of this building <select v-model="seen"><option value="none">nobody else</option><option v-if="t?.workspaceId" value="same">the people of {{ t.workspace }}</option><option value="pick">{{ t?.workspaceId ? 'the people of another workspace' : 'the people of a workspace' }}</option></select></label>
        <div v-if="seen === 'pick'" class="ask-field tenant-who">Which <WorkspacePicker v-model="theirs" :mine="workspaces" :exclude="workspace" /></div>
        <p class="hint">They see what this tenant uses on its own days, and nothing else of the building.</p>
      </fieldset>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button> <button v-if="t" type="button" class="link danger" @click="remove">Remove</button></div>
    </form>
  </Modal>
</template>
