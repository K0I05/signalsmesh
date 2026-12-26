<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type IncidentDetail, type ProposedAction, type SendAction } from '../api'
import { says, signValue } from '../approval'
import { say } from '../dialogs'
import { preview, readSign, type Sign } from '../signs'
import Modal from './Modal.vue'
import SignPreview from './SignPreview.vue'

// What would be sent for an incident, to check, change and send: what a plan
// proposes, or without one a message for the signs around it.
const props = defineProps<{ incident: IncidentDetail; plan?: string }>()
const emit = defineEmits<{ close: []; sent: [] }>()

interface Item {
  a: ProposedAction
  on: boolean
}
// Signs that get the same message are one group with one text.
interface Group {
  title: string
  items: Item[]
  text?: string
  minutes: number
}
const groups = ref<Group[]>([])
const todo = ref<string[]>([])
const about = ref('')
const title = computed(() => props.incident.plans.find((p) => p.id === props.plan)?.name ?? 'Message on signs')
const error = ref('')
const loaded = ref(false)
const signs = ref<Record<string, Sign>>({})

function show(actions: ProposedAction[]) {
  const out: Group[] = []
  for (const a of actions) {
    const text = signValue(a.command, a.params)?.text
    let g = out.find((x) => x.title === a.title && (x.text === text || !a.params))
    if (!g) out.push((g = { title: a.title, items: [], text, minutes: Number(signValue(a.command, a.params)?.minutes ?? 60) }))
    g.items.push({ a, on: !a.problem })
  }
  groups.value = out
}
// Signs around the incident: devices with one of its labels that report a message.
async function signsAround(): Promise<ProposedAction[]> {
  const lists = await Promise.all(Object.entries(props.incident.labels).map(([k, v]) => api.latestMany({ labels: { [k]: v }, streams: ['message'] }).catch(() => [])))
  const holds = new Map((await api.holds(props.incident.workspaceId).catch(() => [])).map((h) => [h.deviceId, h.incident]))
  const used = (d: string) => (holds.get(d)?.id === props.incident.id ? undefined : holds.get(d))
  const found = new Map(lists.flat().filter((r) => r.streams.message).map((r) => [r.device.id, r]))
  return [...found.values()].map((r) => ({
    title: 'Message', command: 'write', params: { stream: 'message', value: { text: '', minutes: 60 } }, ttl: '5m',
    deviceId: r.device.id, deviceName: r.device.name, shows: String(r.streams.message!.value ?? ''), inUse: used(r.device.id),
  }))
}
onMounted(async () => {
  try {
    if (props.plan) {
      const p = await api.proposeResponse(props.incident.id, props.plan)
      about.value = p.about ?? ''
      // Those of a plan that was used before are there already.
      const news = (t: string) => !props.incident.tasks.some((x) => x.planName === p.plan && x.title === t)
      todo.value = [...p.tasks.filter(news), ...p.contacts.filter((c) => news(c.name)).map((c) => `Call ${c.name}`)]
      show(p.actions)
    } else show(await signsAround())
  } catch (e) {
    error.value = (e as Error).message
  }
  loaded.value = true
  const ids = groups.value.filter((g) => g.text !== undefined).flatMap((g) => g.items.filter((i) => i.a.deviceId).slice(0, 2).map((i) => ({ id: i.a.deviceId!, name: i.a.deviceName! })))
  signs.value = Object.fromEntries((await Promise.all(ids.map(readSign))).map((s) => [s.id, s]))
})

// How the text looks, once for each size of sign among those picked.
const looks = (g: Group) => {
  const seen = new Set<string>()
  return g.items.filter((i) => i.on).flatMap((i) => {
    const s = signs.value[i.a.deviceId!]
    const draft = s && preview(s, g.text)
    const size = `${s?.info?.width}x${s?.info?.height}`
    if (!s || !draft || seen.has(size)) return []
    seen.add(size)
    return [{ s, draft }]
  })
}
const chosen = computed((): SendAction[] =>
  groups.value.flatMap((g) =>
    g.items.filter((i) => i.on && !i.a.problem).map(({ a }) => ({
      title: a.title, command: a.command, undo: a.undo, ttl: a.ttl, deviceId: a.deviceId,
      params: g.text === undefined ? a.params : { ...a.params, value: { ...signValue(a.command, a.params), text: g.text, minutes: g.minutes } },
    })),
  ),
)
const empty = computed(() => groups.value.some((g) => g.text !== undefined && !g.text.trim() && g.items.some((i) => i.on)))
const flat = (s: string) => s.replace(/\s*\n\s*/g, ' ')

const busy = ref(false)
async function send() {
  error.value = ''
  busy.value = true
  try {
    await api.respond(props.incident.id, props.plan, chosen.value)
    const n = chosen.value.length
    say(n ? `Sent to ${n} device${n === 1 ? '' : 's'}` : 'Tasks added')
    emit('sent')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal :title="title" wide v-model:error="error" @close="emit('close')">
    <p v-if="!loaded" class="empty">Working out what to send…</p>
    <form v-else class="respond" @submit.prevent="send">
      <p v-if="about">{{ about }}</p>
      <p v-if="!plan && !groups.length" class="empty">No signs with the labels of this incident. Set its labels under “Correct the details”, such as corridor=highway-102.</p>
      <fieldset v-for="(g, n) in groups" :key="n" class="respond-group">
        <legend>{{ g.title }}</legend>
        <template v-if="g.text !== undefined">
          <label class="field">Message <textarea v-model="g.text" rows="3" maxlength="1000" placeholder="CRASH AHEAD&#10;KEEP RIGHT"></textarea></label>
          <div class="respond-looks">
            <template v-for="{ s, draft } in looks(g)" :key="s.id">
              <SignPreview v-for="(page, p) in draft.pages" :key="p" :info="s.info!" :page="page" :label="`${s.name} would show: ${g.text}`" />
              <p v-for="p in draft.problems" :key="p" class="error">{{ s.name }} will probably refuse this: {{ p }}</p>
            </template>
          </div>
        </template>
        <ul class="respond-devices">
          <li v-for="(i, m) in g.items" :key="m">
            <label class="check"><input v-model="i.on" type="checkbox" :disabled="!!i.a.problem" /> <strong>{{ i.a.deviceName ?? 'No device' }}</strong></label>
            <span v-if="i.a.problem" class="hint">Not sent: {{ i.a.problem }}</span>
            <template v-else>
              <span v-if="g.text === undefined">{{ says(i.a.command, i.a.params) }}</span>
              <span v-if="i.a.inUse" class="pill paused">
                in use for {{ i.a.inUse.id ? `incident ${i.a.inUse.number}` : 'an incident of another workspace' }}, which this replaces
              </span>
              <span v-if="i.a.shows" class="hint">shows {{ flat(i.a.shows) }} now</span>
            </template>
          </li>
        </ul>
      </fieldset>
      <p v-if="todo.length" class="hint">Adds to the tasks: {{ todo.join(' · ') }}</p>
      <p v-if="chosen.length" class="hint">It stays while the incident is open and is taken back when you close it. Automations ask first before they send anything else there.</p>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy || empty || (!chosen.length && !todo.length)">
          {{ chosen.length ? `Send to ${chosen.length} device${chosen.length === 1 ? '' : 's'}` : 'Add the tasks' }}
        </button>
      </div>
    </form>
  </Modal>
</template>
