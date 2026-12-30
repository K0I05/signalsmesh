<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type RoadFile } from '../api'
import { say } from '../dialogs'
import { hasRole, tree } from '../workspace'
import Modal from './Modal.vue'

// Makes roads from a file with their lines.
const props = defineProps<{ workspace: string }>()
const emit = defineEmits<{ close: []; added: [] }>()
const editable = computed(() => tree.value.filter((t) => hasRole(t.ws.id, 'editor')))
const ws = ref(hasRole(props.workspace, 'editor') ? props.workspace : (editable.value[0]?.ws.id ?? ''))
const file = ref<File | null>(null)
const name = ref('')
const found = ref<RoadFile>()
const picked = ref<Set<string>>(new Set())
const search = ref('')
const busy = ref(false)
const error = ref('')
const shown = computed(() => (found.value?.roads ?? []).filter((r) => r.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const SHOWN = 200
async function run(fn: () => Promise<void>) {
  busy.value = true
  error.value = ''
  try {
    await fn()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const read = () => run(async () => {
  found.value = undefined
  const r = await api.importRoads(ws.value, file.value!, { name: name.value.trim(), dryRun: true })
  found.value = r
  picked.value = new Set(r.roads.length <= 20 ? r.roads.filter((x) => !x.skipped).map((x) => x.name) : [])
})
const add = () => run(async () => {
  const r = await api.importRoads(ws.value, file.value!, { name: name.value.trim(), only: [...picked.value] })
  say(`${r.created} road${r.created === 1 ? '' : 's'} added. Their forecasts come within a few minutes.`)
  emit('added')
})
function toggle(n: string) {
  const next = new Set(picked.value)
  if (!next.delete(n)) next.add(n)
  picked.value = next
}
const all = computed(() => shown.value.filter((r) => !r.skipped))
const allPicked = computed(() => all.value.length > 0 && all.value.every((r) => picked.value.has(r.name)))
function toggleAll() {
  const next = new Set(picked.value)
  for (const r of all.value) if (allPicked.value) next.delete(r.name)
  else next.add(r.name)
  picked.value = next
}
</script>

<template>
  <Modal help="road-network#from-a-file" v-model:error="error" title="Add roads from a file" wide @close="emit('close')">
    <form class="form" @submit.prevent="read">
      <p class="hint full">A GeoJSON file with the lines of roads, in degrees. Lines with the same name that meet become one road, and long ones are divided every 50 km. The property <code>bridge</code> marks bridges, <code>surface</code> concrete.</p>
      <label class="full">File <input type="file" accept=".geojson,.json,application/geo+json,application/json" required @change="((file = ($event.target as HTMLInputElement).files?.[0] ?? null), (found = undefined))" /></label>
      <label>Property with the name <input v-model="name" placeholder="found by itself" /></label>
      <label>Add them to <select v-model="ws" required><option v-for="t in editable" :key="t.ws.id" :value="t.ws.id">{{ t.ws.name }}</option></select></label>
      <button type="submit" :disabled="busy || !file" :class="{ secondary: found }">{{ busy && !found ? 'Reading…' : 'Read the file' }}</button>
    </form>
    <template v-if="found">
      <div class="section-head"><strong>{{ found.roads.length }} road{{ found.roads.length === 1 ? '' : 's' }} in the file</strong><input v-if="found.roads.length > 10" v-model="search" type="search" placeholder="Find" aria-label="Find a road" /></div>
      <p v-if="found.nameless" class="hint">{{ found.nameless }} lines without a name are left out.</p>
      <div class="sites">
        <table>
          <thead><tr><th><input type="checkbox" :checked="allPicked" aria-label="All of these" @change="toggleAll" /></th><th>Road</th><th class="n">Length</th><th class="n">Bridges</th></tr></thead>
          <tbody>
            <tr v-for="r in shown.slice(0, SHOWN)" :key="r.name">
              <td><input type="checkbox" :checked="picked.has(r.name)" :disabled="!!r.skipped" :aria-label="r.name" @change="toggle(r.name)" /></td>
              <td>{{ r.name }}<small v-if="r.skipped" class="sub">{{ r.skipped }}</small></td>
              <td class="n">{{ r.km }} km</td><td class="n">{{ r.bridges || '' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="shown.length > SHOWN" class="hint">The first {{ SHOWN }} are shown. Search for the others.</p>
      <button type="button" :disabled="busy || !picked.size" @click="add">Add {{ picked.size }} road{{ picked.size === 1 ? '' : 's' }}</button>
    </template>
  </Modal>
</template>
