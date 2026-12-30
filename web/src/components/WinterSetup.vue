<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type MapRoad, type WinterRoute, type WinterSetup } from '../api'
import { say } from '../dialogs'
import { TARGET } from '../winter'
import Modal from './Modal.vue'

// A new route, or the settings of one.
const props = defineProps<{ workspace: string; route?: WinterRoute }>()
const emit = defineEmits<{ close: []; saved: [id: string] }>()
const s = props.route?.setup
const name = ref(props.route?.name ?? '')
const form = ref({
  enabled: s?.enabled ?? true, target: s?.target ?? ('bare' as const), lanes: s?.lanes || 2, trucks: s?.trucks || 1, load: s?.load || 10, speed: s?.speed || 40,
  round: (s?.round || '') as number | '', salt: s?.salt ?? true, brine: s?.brine ?? false, sand: s?.sand ?? false, dry: s?.dry ?? false,
})
const chosen = ref<string[]>([...(s?.roads ?? [])])
const roads = ref<MapRoad[]>()
const search = ref('')
const error = ref('')
onMounted(async () => {
  try {
    roads.value = (await api.stretches(props.workspace)).roads.filter((r) => r.enabled || chosen.value.includes(r.id))
  } catch (e) {
    error.value = (e as Error).message
  }
})
const shown = computed(() => {
  const words = search.value.toLowerCase().split(/\s+/).filter(Boolean)
  return (roads.value ?? []).filter((r) => words.every((w) => r.name.toLowerCase().includes(w)))
})
// Roads that are gone or not to be seen would stay in the route unseen.
const lost = computed(() => (roads.value ? chosen.value.filter((id) => !roads.value!.some((r) => r.id === id)) : []))
const busy = ref(false)
let made = props.route?.id ?? '' // so that a second try does not add another one
async function save() {
  busy.value = true
  error.value = ''
  try {
    if (!chosen.value.length && form.value.enabled) throw new Error('Choose at least one road.')
    made ||= (await api.createAsset({ workspaceId: props.workspace, name: name.value.trim(), labels: { kind: 'winter-route' } })).id
    const setup: WinterSetup = { ...form.value, round: form.value.round || undefined, roads: chosen.value }
    await api.putAttributes(made, 'server', { winter_route: setup })
    say(form.value.enabled ? 'Saved. The plan comes within a few minutes.' : 'Saved. This route gets no advice.')
    emit('saved', made)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="winter-maintenance#add-a-route" v-model:error="error" :title="route ? `${route.name}: settings` : 'Add a route'" wide @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label v-if="!route" class="full">Name <input v-model="name" required maxlength="200" placeholder="Route 4, night shift" /></label>
      <label v-else class="check wide"><input v-model="form.enabled" type="checkbox" /> Work out a plan every hour</label>
      <fieldset class="work-part">
        <legend>Roads, in the order of the round</legend>
        <p v-if="roads && !roads.length">No road here is forecast stretch by stretch yet. Add roads on the page <RouterLink to="/roads">Road forecast</RouterLink> first.</p>
        <template v-else>
          <input v-if="(roads?.length ?? 0) > 12" v-model="search" type="search" placeholder="Find a road" aria-label="Find a road" />
          <div class="winter-roads">
            <label v-for="r in shown" :key="r.id" class="check"><input v-model="chosen" type="checkbox" :value="r.id" /> {{ r.name }}<small v-if="chosen.includes(r.id)" class="winter-nth">{{ chosen.indexOf(r.id) + 1 }}</small></label>
          </div>
        </template>
        <p v-if="lost.length" class="hint">{{ lost.length }} {{ lost.length === 1 ? 'road' : 'roads' }} of this route no longer exist or belong to another workspace. <button type="button" class="link" @click="chosen = chosen.filter((id) => !lost.includes(id))">Leave out</button></p>
      </fieldset>
      <label>The road is to be <select v-model="form.target"><option v-for="(t, k) in TARGET" :key="k" :value="k">{{ t }}</option></select></label>
      <label>Lanes, both directions <input v-model.number="form.lanes" type="number" min="1" max="12" required /></label>
      <label>Trucks <input v-model.number="form.trucks" type="number" min="1" max="100" required /></label>
      <label>Load of a truck (t) <input v-model.number="form.load" type="number" min="0.1" max="50" step="any" required /></label>
      <label>Speed at work (km/h) <input v-model.number="form.speed" type="number" min="5" max="100" required /></label>
      <label>Hours for one round <input v-model.number="form.round" type="number" min="0.1" max="12" step="any" placeholder="worked out" /></label>
      <fieldset class="work-part">
        <legend>What the trucks can spread</legend>
        <label class="check"><input v-model="form.salt" type="checkbox" /> Salt</label>
        <label class="check"><input v-model="form.brine" type="checkbox" /> Brine alone, against frost</label>
        <label class="check"><input v-model="form.sand" type="checkbox" /> Sand, when it is too cold for salt</label>
        <label v-if="form.salt" class="check"><input v-model="form.dry" type="checkbox" /> The salt is spread dry, so about a third of it is lost</label>
      </fieldset>
      <div class="full"><button type="submit" :disabled="busy">Save</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
