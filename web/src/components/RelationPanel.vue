<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Relation, type Relations, type Thing } from '../api'
import { confirm, say } from '../dialogs'
import { HIDDEN, holds, verb } from '../relations'
import { hasRole } from '../workspace'
import AffectsView from './AffectsView.vue'
import RelationDialog from './RelationDialog.vue'

// How one device or asset hangs together with others.
const props = defineProps<{ thing: { id: string; name: string; ownerWorkspace: string }; canEdit: boolean; bump?: number }>()
const got = ref<Relations>()
const error = ref('')
const changes = ref(0)
async function load() {
  try {
    got.value = await api.relationsOf(props.thing.id)
    error.value = ''
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.thing.id, load, { immediate: true })
const rows = computed(() =>
  (got.value?.items ?? []).map((r) => {
    const back = r.to === props.thing.id
    const id = back ? r.from : r.to
    return { r, says: verb(r, back), other: id ? got.value!.things[id] : undefined, planned: !holds(r) }
  }),
)

const all = ref<Thing[]>([])
const adding = ref(false)
async function add() {
  try {
    const [d, a] = await Promise.all([api.listDevices(), api.assets()])
    all.value = [...d.map((x) => ({ ...x, kind: 'device' as const })), ...a.map((x) => ({ ...x, kind: 'asset' as const }))]
      .filter((x) => hasRole(x.ownerWorkspace, 'editor'))
      .map((x) => ({ id: x.id, name: x.name, kind: x.kind, type: x.labels.kind, workspaceId: x.ownerWorkspace }))
    adding.value = true
  } catch (e) {
    error.value = (e as Error).message
  }
}
function changed() {
  changes.value++
  load()
}
async function end(r: Relation, name: string) {
  if (!(await confirm(`End the relationship with ${name}?`, { text: 'It no longer holds from now on. The past keeps it.', action: 'End it', danger: false }))) return
  try {
    await api.updateRelation(r.id, { endsAt: new Date().toISOString() })
    say('Ended')
    changed()
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="section-head">
    <strong>How it hangs together</strong>
    <button v-if="canEdit" type="button" class="small secondary" @click="add">Add</button>
  </div>
  <table>
    <tbody>
      <tr v-for="{ r, says, other, planned } in rows" :key="r.id">
        <td class="muted nowrap">{{ says }}</td>
        <td>
          <RouterLink v-if="other" class="name" :to="other.kind === 'device' ? { path: '/devices', query: { device: other.id } } : { path: '/assets', query: { asset: other.id } }">{{ other.name }}</RouterLink>
          <span v-else class="muted">{{ HIDDEN }}</span>
          <span v-if="other?.alarm" class="pill" :class="'sev-' + other.alarm">{{ other.alarm }}</span>
          <span v-if="planned" class="pill">from {{ new Date(r.startsAt).toLocaleDateString() }}</span>
          <div v-if="r.note" class="hint">{{ r.note }}</div>
        </td>
        <td class="actions"><button v-if="r.canEdit" type="button" class="small secondary" @click="end(r, other?.name ?? 'it')">End</button></td>
      </tr>
      <tr v-if="!rows.length"><td class="empty">{{ got ? 'Nothing is said yet about what it is in, what feeds it or what it serves.' : 'Loading…' }}</td></tr>
    </tbody>
  </table>
  <h3>If it stops</h3>
  <AffectsView :thing="thing.id" :name="thing.name" :bump="changes + (bump ?? 0)" @pick="(id) => $router.push({ path: '/relationships', query: { thing: id } })" />
  <p><RouterLink :to="{ path: '/relationships', query: { thing: thing.id } }">Show it in the diagram</RouterLink></p>
  <RelationDialog v-if="adding" :things="all" :one="thing.id" @close="adding = false" @saved="changed" />
</template>
