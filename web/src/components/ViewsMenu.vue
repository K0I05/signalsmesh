<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type MapView } from '../api'
import { confirm, say } from '../dialogs'
import { hasRole } from '../workspace'
import Modal from './Modal.vue'

// Saved views of the map: filters, and a part of the map if wanted. One can
// be the view this browser starts with.
const props = defineProps<{ workspace: string; now: () => MapView['spec'] }>()
const emit = defineEmits<{ show: [v: MapView | null, first: boolean] }>()

const views = ref<MapView[]>([])
const picked = ref('')
const error = ref('')
const KEY = 'signalsmesh.startView'
const starts = ref<Record<string, string>>(JSON.parse(localStorage.getItem(KEY) ?? '{}'))
const start = computed(() => starts.value[props.workspace] ?? '')

async function load(first: boolean) {
  const ws = props.workspace
  const list = ws ? await api.mapViews(ws).catch(() => []) : []
  if (ws !== props.workspace) return
  views.value = list
  if (first) {
    picked.value = list.some((v) => v.id === start.value) ? start.value : ''
    emit('show', list.find((v) => v.id === picked.value) ?? null, true)
  }
}
watch(() => props.workspace, () => load(true), { immediate: true })
function show(id: string) {
  picked.value = id
  emit('show', views.value.find((v) => v.id === id) ?? null, false)
}
function startWith(id: string) {
  starts.value = { ...starts.value, [props.workspace]: id }
  localStorage.setItem(KEY, JSON.stringify(starts.value))
}

const managing = ref(false)
const form = ref({ name: '', shared: false, place: true })
const mayShare = computed(() => hasRole(props.workspace, 'editor'))
function manage() {
  const v = views.value.find((v) => v.id === picked.value)
  form.value = { name: v?.name ?? '', shared: v?.shared ?? false, place: !v || !!v.spec.center }
  managing.value = true
}
async function save() {
  error.value = ''
  try {
    const spec = props.now()
    if (!form.value.place) delete spec.center, delete spec.zoom
    const v = await api.saveMapView(props.workspace, { name: form.value.name, shared: form.value.shared && mayShare.value, spec })
    await load(false)
    picked.value = v.id
    managing.value = false
    say('View saved')
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function remove(v: MapView) {
  if (!(await confirm(`Delete the view “${v.name}”?`, { text: v.shared ? 'It goes away for everyone in the workspace.' : undefined }))) return
  error.value = ''
  try {
    await api.deleteMapView(v.id)
    if (picked.value === v.id) picked.value = ''
    await load(false)
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <span class="views">
    <select v-if="views.length" :value="picked" aria-label="Saved view" @change="show(($event.target as HTMLSelectElement).value)">
      <option value="">Everything</option>
      <option v-for="v in views" :key="v.id" :value="v.id">{{ v.name }}</option>
    </select>
    <button type="button" class="secondary small" @click="manage">{{ views.length ? 'Views' : 'Save view' }}</button>
  </span>
  <Modal v-if="managing" title="Views of the map" v-model:error="error" @close="managing = false">
    <form class="form" @submit.prevent="save">
      <label class="full">Save what you see now as <input v-model="form.name" required maxlength="100" placeholder="West side, wind warnings" /><span class="hint">A view with the same name is replaced.</span></label>
      <label class="check full"><input v-model="form.place" type="checkbox" /> With this part of the map, not only the filters</label>
      <label v-if="mayShare" class="check full"><input v-model="form.shared" type="checkbox" /> For everyone in this workspace</label>
      <div class="modal-foot"><button type="submit" :disabled="!form.name.trim()">Save view</button></div>
    </form>
    <template v-if="views.length">
      <h3>Saved views</h3>
      <ul class="system-list">
        <li>
          <label class="grow-name row"><input type="radio" name="start-view" :checked="!views.some((v) => v.id === start)" @change="startWith('')" /> Start with everything</label>
        </li>
        <li v-for="v in views" :key="v.id">
          <label class="grow-name row"><input type="radio" name="start-view" :checked="v.id === start" @change="startWith(v.id)" /> Start with “{{ v.name }}”</label>
          <small>{{ v.shared ? 'everyone' : 'only you' }}</small>
          <button v-if="!v.shared || mayShare" type="button" class="secondary small" @click="remove(v)">Delete</button>
        </li>
      </ul>
      <p class="hint">Where the page starts is kept in this browser.</p>
    </template>
  </Modal>
</template>
