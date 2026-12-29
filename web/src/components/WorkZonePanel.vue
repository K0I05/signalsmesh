<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type WorkZoneDetail } from '../api'
import { clock } from '../approval'
import { when } from '../composables'
import { ask, confirm, say } from '../dialogs'
import { fromInput, toInput } from '../incident'
import { EFFECTS, MOVES, STATE, WORK, between, road, span, wordFor } from '../work'
import { current } from '../workspace'
import LaneStrip from './LaneStrip.vue'
import Modal from './Modal.vue'
import WorkZoneLine from './WorkZoneLine.vue'

// One work zone: the plan, and what happens there now.
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ close: []; changed: []; edit: [WorkZoneDetail] }>()

const z = ref<WorkZoneDetail | null>(null)
const error = ref('')
const busy = ref(false)
async function load() {
  try {
    z.value = await api.workZone(props.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => props.id, load, { immediate: true })
defineExpose({ load })
const timer = setInterval(() => !document.hidden && load(), 30000)
onUnmounted(() => clearInterval(timer))

const s = computed(() => z.value!.spec)
async function note(p: Parameters<typeof api.progressWorkZone>[1], done: string) {
  error.value = ''
  busy.value = true
  try {
    await api.progressWorkZone(props.id, p)
    say(done)
    await load()
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
const now = () => new Date().toISOString()
async function at(key: 'beganAt' | 'endedAt', title: string) {
  const had = s.value[key]
  const v = await ask(title, { label: 'At', type: 'datetime-local', value: toInput(had), action: 'Save', optional: !!had, text: had ? 'Empty it to take the time back.' : undefined })
  if (v !== null) await note({ [key]: v ? fromInput(v) : null }, 'Time saved')
}
async function cancel() {
  if (await confirm('Cancel this work?', { text: 'It leaves the map and the feed. You can take this back.', action: 'Cancel the work' })) await note({ cancelled: true }, 'Work cancelled')
}
async function remove() {
  if (!(await confirm(`Delete ${z.value!.name}?`, { text: 'Its record is gone for good. To keep a record, cancel it or let it end.' }))) return
  try {
    await api.deleteWorkZone(props.id)
    say('Work zone deleted')
    emit('changed')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  }
}
const isOver = computed(() => z.value?.state === 'ended' || z.value?.state === 'cancelled')
</script>

<template>
  <Modal :title="z?.name ?? 'Work zone'" side v-model:error="error" @close="emit('close')">
    <p v-if="!z" class="empty">Loading…</p>
    <template v-else>
      <p class="facts">
        <span class="pill" :class="STATE[z.state].pill">{{ STATE[z.state].name }}</span>
        <span>{{ [road(s), between(s)].filter(Boolean).join(', ') }}</span>
        <span v-if="z.sharedBy" class="pill shared">shared by {{ z.sharedBy }}</span>
        <span v-if="s.publish" class="pill">in the feed</span>
      </p>
      <p v-if="z.state === 'overdue'" class="radar-says bad">The planned end, {{ when(s.ends) }}, is past. Drivers are still told that it goes on. Say when it ended, or change the plan.</p>

      <div v-if="z.canEdit" class="work-do">
        <template v-if="z.state === 'cancelled'"><button type="button" class="secondary" :disabled="busy" @click="note({ cancelled: false }, 'Planned again')">Take the cancellation back</button></template>
        <template v-else-if="s.endedAt"><button type="button" class="secondary" :disabled="busy" @click="note({ endedAt: null }, 'It goes on')">It goes on after all</button></template>
        <template v-else>
          <button v-if="!s.beganAt" type="button" :disabled="busy" @click="note({ beganAt: now() }, 'Work began')">Work began now</button>
          <button v-else type="button" :disabled="busy" @click="note({ endedAt: now() }, 'Work ended')">Work ended now</button>
          <button v-if="!isOver && s.workers !== true" type="button" class="secondary" :disabled="busy" @click="note({ workers: true }, 'Workers are there')">Workers are there</button>
          <button v-if="!isOver && s.workers !== false" type="button" class="secondary" :disabled="busy" @click="note({ workers: false }, 'No workers there')">No workers there</button>
          <button v-if="!s.beganAt" type="button" class="secondary" :disabled="busy" @click="cancel">Cancel the work</button>
        </template>
      </div>

      <dl class="work-facts">
        <dt>Planned</dt><dd>{{ span(s.starts, s.ends) }}</dd>
        <dt>Began</dt>
        <dd>{{ s.beganAt ? when(s.beganAt) : 'nobody said so yet' }} <button v-if="z.canEdit" type="button" class="link" @click="at('beganAt', 'When it began')">{{ s.beganAt ? 'Correct' : 'Earlier' }}</button></dd>
        <template v-if="s.beganAt || s.endedAt">
          <dt>Ended</dt>
          <dd>{{ s.endedAt ? when(s.endedAt) : 'not yet' }} <button v-if="z.canEdit" type="button" class="link" @click="at('endedAt', 'When it ended')">{{ s.endedAt ? 'Correct' : 'Earlier' }}</button></dd>
        </template>
        <template v-if="s.workers !== undefined"><dt>Workers</dt><dd><strong v-if="s.workers">there</strong><template v-else>none there</template> <span class="hint">as of {{ clock(s.workersAt!) }}</span></dd></template>
        <dt>Traffic</dt><dd>{{ wordFor(EFFECTS, z.effect) }}</dd>
        <template v-if="s.lanes?.length"><dt>Lanes</dt><dd><LaneStrip :lanes="s.lanes" /></dd></template>
        <template v-if="s.speedKph"><dt>Speed limit</dt><dd>{{ s.speedKph }} km/h</dd></template>
        <template v-if="s.work?.length"><dt>Work</dt><dd>{{ s.work.map((w) => wordFor(WORK, w)).join(', ') }}</dd></template>
        <template v-if="s.moves"><dt>Moves</dt><dd>{{ wordFor(MOVES, s.moves) }}</dd></template>
        <template v-if="z.devices.length"><dt>Devices</dt><dd class="work-devices"><RouterLink v-for="d in z.devices" :key="d.id" :to="{ path: '/devices', query: { device: d.id } }">{{ d.name }}</RouterLink></dd></template>
      </dl>
      <p v-if="s.description" class="work-about">{{ s.description }}</p>
      <WorkZoneLine :key="JSON.stringify(s.path)" :model-value="s.path" :workspace="z.sharedBy ? current : z.ownerWorkspace" />
      <p v-if="Object.keys(z.labels).length" class="incident-labels"><span v-for="(v, k) in z.labels" :key="k" class="tag">{{ k }}={{ v }}</span></p>
      <div v-if="z.canEdit" class="modal-foot">
        <button type="button" class="danger" @click="remove">Delete</button>
        <button type="button" class="secondary" @click="emit('edit', z)">Change the plan</button>
      </div>
    </template>
  </Modal>
</template>
