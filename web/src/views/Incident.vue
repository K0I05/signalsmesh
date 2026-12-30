<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ApiError, api, type Device, type IncidentAction, type IncidentDetail, type IncidentTask, type IncidentTime } from '../api'
import { clock, says } from '../approval'
import { countIncidents } from '../attention'
import { when } from '../composables'
import { ask, confirm, say } from '../dialogs'
import { OUTCOMES, TIMES, fromInput, kindName, lasted, severityClass, stateOf, toInput } from '../incident'
import { debounce, useLive } from '../live'
import { loadWorkspaces, nameOf } from '../workspace'
import type { LatLon } from '../map'
import CameraWidget from '../widgets/CameraWidget.vue'
import HelpButton from '../components/HelpButton.vue'
import IncidentForm from '../components/IncidentForm.vue'
import IncidentMap from '../components/IncidentMap.vue'
import IncidentShares from '../components/IncidentShares.vue'
import Modal from '../components/Modal.vue'
import RespondModal from '../components/RespondModal.vue'

const route = useRoute()
const id = computed(() => String(route.params.id))
const it = ref<IncidentDetail | null>(null)
const error = ref('')
const now = ref(Date.now())
const tick = ref(0)
let ended = false // nothing left to follow
async function load() {
  if (ended) return
  const asked = id.value
  try {
    const got = await api.incident(asked)
    if (asked !== id.value) return
    it.value = got
  } catch (e) {
    error.value = (e as Error).message
    // Its owner ended the share: what was seen goes too.
    if (it.value?.shared && e instanceof ApiError && e.status === 404) {
      error.value = `${it.value.shared.by} no longer shares this incident with you.`
      ended = true
      it.value = null
      countIncidents()
    }
  }
}
onMounted(() => loadWorkspaces().catch(() => {}))
watch(id, () => ((it.value = null), (ended = false), (error.value = ''), load()), { immediate: true })
const soon = debounce(load, 300)
const devices = computed(() => [...new Set((it.value?.actions ?? []).map((a) => a.deviceId).filter((d): d is string => !!d))])
useLive(computed(() => [id.value, ...devices.value]), soon, soon)
const timer = setInterval(() => {
  if (document.hidden) return
  now.value = Date.now()
  tick.value++
  load()
}, 10000)
onUnmounted(() => clearInterval(timer))

const busy = ref(false)
async function attempt(fn: () => Promise<unknown>, done = '') {
  error.value = ''
  busy.value = true
  try {
    await fn()
    if (done) say(done)
    await load()
    countIncidents()
    return true
  } catch (e) {
    error.value = (e as Error).message
    return false
  } finally {
    busy.value = false
  }
}
const open = computed(() => !!it.value && !it.value.closedAt)
const mayChange = computed(() => open.value && it.value!.canEdit)

// ---- Times ----
const mark = (k: IncidentTime) => attempt(() => api.updateIncident(id.value, { times: { [k]: new Date().toISOString() } }))
async function setTime(k: IncidentTime, name: string, at?: string) {
  const v = await ask(name, { label: 'At', type: 'datetime-local', value: toInput(at), action: 'Save', optional: !!at, text: at ? 'Empty it to take the time back.' : undefined })
  if (v !== null) await attempt(() => api.updateIncident(id.value, { times: { [k]: v ? fromInput(v) : null } }))
}

// ---- Response ----
const using = ref<string | null>(null) // a plan's ID, '' for a message of one's own
const plans = computed(() => [...(it.value?.plans ?? [])].sort((a, b) => Number(b.suggested) - Number(a.suggested)))
interface Group {
  key: string
  title: string
  what: string
  list: IncidentAction[]
}
const group = (list: IncidentAction[]) => {
  const out: Group[] = []
  for (const a of list) {
    const what = says(a.command, a.params)
    const key = `${a.title}|${what}`
    const g = out.find((x) => x.key === key)
    if (g) g.list.push(a)
    else out.push({ key, title: a.title, what, list: [a] })
  }
  return out
}
// One-off commands, such as turning a camera, are listed too until they are repeated.
const latest = (a: IncidentAction) => !it.value!.actions.some((b) => b !== a && b.deviceId === a.deviceId && b.title === a.title && b.createdAt > a.createdAt)
const isNow = (a: IncidentAction) => !a.endedAt && (a.active || latest(a))
// What failed stays in view until something else was sent there.
const failed = (a: IncidentAction) => !!a.endedAt && stateOf(a).pill === 'failed' && latest(a)
const current = computed(() => group((it.value?.actions ?? []).filter((a) => isNow(a) || failed(a))))
const earlier = computed(() => (it.value?.actions ?? []).filter((a) => !isNow(a) && !failed(a)))
const inEffect = computed(() => (it.value?.actions ?? []).filter((a) => a.active))
async function takeBack(list: IncidentAction[], what: string) {
  const reason = await ask(`Take back ${what}?`, { label: 'Reason', optional: true, action: 'Take back', text: 'The devices go back to what they do by themselves.' })
  if (reason !== null) await attempt(() => api.endResponse(id.value, list.map((a) => a.id), reason), 'Taken back')
}
const again = (a: IncidentAction) =>
  attempt(() => api.respond(id.value, undefined, [{ title: a.title, command: a.command, params: a.params, undo: a.undo, deviceId: a.deviceId, ttl: '5m' }]), 'Sent again')

// ---- Tasks and calls ----
const newTask = ref('')
async function addTask() {
  if (await attempt(() => api.addIncidentTask(id.value, { title: newTask.value }))) newTask.value = ''
}
async function finish(t: IncidentTask, done: boolean) {
  let result = ''
  if (done && t.contact) {
    const said = await ask(`Called ${t.title}`, { label: 'What they said', optional: true, action: 'Done' })
    if (said === null) return void load().then(() => (redraw.value++)) // the box goes back to unticked
    result = said
  }
  await attempt(() => api.finishIncidentTask(id.value, t.id, done, result))
}
const redraw = ref(0)

// ---- Log ----
const note = ref('')
const forPartners = ref(false)
const partners = computed(() => (it.value?.shares ?? []).filter((s) => !s.endedAt && (!s.expiresAt || Date.parse(s.expiresAt) > now.value)))
async function write() {
  if (await attempt(() => api.addIncidentNote(id.value, note.value, forPartners.value && partners.value.length > 0))) {
    note.value = ''
    forPartners.value = false // the next one stays inside unless they say so again
  }
}
const log = computed(() => [...(it.value?.log ?? [])].reverse())

// ---- Place ----
const placing = ref(false)
async function place(p: LatLon) {
  placing.value = false
  await attempt(() => api.updateIncident(id.value, { position: p }), 'Position saved')
}

// Cameras that share a label with the incident.
const cameras = ref<Device[]>([])
watch(() => JSON.stringify(it.value?.labels ?? {}), async (l) => {
  const labels = Object.entries(JSON.parse(l) as Record<string, string>)
  const all = labels.length ? await api.cameras().catch(() => []) : []
  cameras.value = all.map((c) => c.device).filter((d) => labels.some(([k, v]) => d.labels[k] === v)).slice(0, 12)
}, { immediate: true })

// ---- Details, closing ----
const correcting = ref(false)
const closing = ref(false)
const end = ref<{ outcome: string; note: string }>({ outcome: 'resolved', note: '' })
const closeError = ref('')
async function close() {
  closeError.value = ''
  busy.value = true
  try {
    await api.closeIncident(id.value, end.value.outcome, end.value.note)
    say('Incident closed')
    closing.value = false
    await load()
    countIncidents()
  } catch (e) {
    closeError.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
async function reopen() {
  if (await confirm('Open it again?', { text: 'What was taken back from the devices stays so until you send it again.', action: 'Open again', danger: false })) await attempt(() => api.reopenIncident(id.value), 'Open again')
}
const undone = computed(() => (it.value?.tasks ?? []).filter((t) => !t.doneAt).length)
</script>

<template>
  <p v-if="!it && error" class="error">{{ error }}</p>
  <p v-else-if="!it" class="empty">Loading…</p>
  <template v-else>
    <header class="page-head">
      <div>
        <p class="page-scope"><RouterLink to="/incidents">Incidents</RouterLink> · {{ it.shared?.by ?? nameOf(it.workspaceId) }}</p>
        <h1>{{ it.number }}. {{ it.title }} <HelpButton /></h1>
        <p class="incident-facts">
          <span class="pill" :class="severityClass(it.severity)">{{ it.severity }}</span>
          <span>{{ kindName(it.kind) }}</span>
          <span v-if="it.location">{{ it.location }}</span>
          <strong v-if="it.lanes">{{ it.lanes }}</strong>
          <span v-if="it.closedAt" class="pill done">{{ OUTCOMES.find(([k]) => k === it!.outcome)?.[1] }}, closed {{ clock(it.closedAt) }}{{ it.closedBy ? ` by ${it.closedBy}` : '' }}</span>
        </p>
      </div>
      <div v-if="it.canEdit || !it.shared" class="page-actions">
        <RouterLink v-if="!it.shared" class="button secondary" :to="{ path: '/replay', query: { at: it.createdAt } }">Replay</RouterLink>
        <template v-if="it.canEdit && open">
          <button type="button" class="secondary" @click="correcting = true">Correct the details</button>
          <button type="button" @click="((end = { outcome: 'resolved', note: '' }), (closing = true))">Close incident</button>
        </template>
        <button v-else-if="it.canEdit" type="button" class="secondary" @click="reopen">Open again</button>
      </div>
    </header>
    <p v-if="it.shared" class="incident-shared" role="note">
      <strong>{{ it.shared.by }}</strong> shares this incident with {{ it.shared.with }}{{ it.shared.expiresAt ? ` until ${when(it.shared.expiresAt)}` : '' }}.
      {{ it.shared.notes ? 'You see it live, and what you write in the log reaches them.' : 'You see it live.' }} {{ it.shared.by }} runs it and can end the share.
    </p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>

    <div class="incident">
      <div>
        <section v-if="!it.shared || it.shared.response" class="card incident-part">
          <div class="incident-head">
            <h2>Response</h2>
            <button v-if="mayChange && inEffect.length > 1" type="button" class="secondary small" :disabled="busy" @click="takeBack(inEffect, 'all of it')">Take back all {{ inEffect.length }}</button>
          </div>
          <div v-if="mayChange" class="incident-plans">
            <button v-for="p in plans" :key="p.id" type="button" :class="{ secondary: !p.suggested }" :title="p.about" @click="using = p.id">{{ p.name }}</button>
            <button type="button" class="secondary" @click="using = ''">Message on signs</button>
          </div>
          <p v-if="mayChange && plans.length" class="hint">Plans in blue fit this kind of incident. You see what they would send before anything goes out.</p>
          <p v-else-if="mayChange" class="hint">There are no <RouterLink :to="{ path: '/incidents', query: { view: 'plans' } }">response plans</RouterLink> for this workspace yet.</p>
          <div v-for="g in current" :key="g.key" class="incident-group">
            <div><strong>{{ g.title }}</strong><div class="hint">{{ g.what }}</div></div>
            <ul>
              <li v-for="a in g.list" :key="a.id">
                <RouterLink v-if="a.deviceId" :to="{ path: '/devices', query: { device: a.deviceId } }">{{ a.deviceName }}</RouterLink><span v-else>{{ a.deviceName }}</span>
                <span class="pill" :class="stateOf(a).pill">{{ stateOf(a).text }}</span>
                <span class="hint" :title="`${when(a.createdAt)}, by ${a.createdBy}`">since {{ clock(a.createdAt) }}</span>
                <span v-if="mayChange" class="incident-do">
                  <button v-if="a.active" type="button" class="link" :disabled="busy" @click="takeBack([a], `“${a.title}” on ${a.deviceName}`)">Take back</button>
                  <button v-if="!a.active || a.showing === false" type="button" class="link" :disabled="busy || !a.deviceId" @click="again(a)">Send again</button>
                </span>
                <div v-if="stateOf(a).problem" class="error">{{ stateOf(a).problem }}</div>
              </li>
            </ul>
          </div>
          <p v-if="!current.length" class="empty">Nothing {{ open ? 'has been sent to devices, or all of it was taken back' : 'is in effect' }}.</p>
          <details v-if="earlier.length">
            <summary>Earlier ({{ earlier.length }})</summary>
            <ul class="incident-earlier">
              <li v-for="a in earlier" :key="a.id">
                <strong>{{ a.title }}</strong> on {{ a.deviceName }}: {{ says(a.command, a.params) }}
                <div class="hint">
                  {{ clock(a.createdAt) }}{{ a.endedAt ? ` to ${clock(a.endedAt)}` : '' }}, sent by {{ a.createdBy }}{{ a.endedAt ? `, ${stateOf(a).text}${a.endedBy ? ` by ${a.endedBy}` : ''}${a.endReason ? `: ${a.endReason.replace(/^replaced /, '')}` : ''}` : '' }}
                  <button v-if="mayChange && a.deviceId && latest(a)" type="button" class="link" :disabled="busy" @click="again(a)">Send again</button>
                </div>
              </li>
            </ul>
          </details>
        </section>

        <section v-if="!it.shared" class="card incident-part">
          <h2>Tasks and calls <small v-if="undone" class="muted">{{ undone }} to do</small></h2>
          <ul :key="redraw" class="incident-tasks">
            <li v-for="t in it.tasks" :key="t.id">
              <label class="check">
                <input type="checkbox" :checked="!!t.doneAt" :disabled="!mayChange || busy" @change="finish(t, ($event.target as HTMLInputElement).checked)" />
                <span :class="{ muted: t.doneAt }">{{ t.contact ? `Call ${t.title}` : t.title }}<template v-if="t.contact?.role">, {{ t.contact.role }}</template></span>
              </label>
              <a v-if="t.contact?.phone" :href="`tel:${t.contact.phone.replace(/[^+\d]/g, '')}`">{{ t.contact.phone }}</a>
              <a v-if="t.contact?.email" :href="`mailto:${t.contact.email}`">{{ t.contact.email }}</a>
              <div v-if="t.doneAt" class="hint">{{ clock(t.doneAt) }} by {{ t.doneBy }}{{ t.result ? `: ${t.result}` : '' }}</div>
            </li>
          </ul>
          <p v-if="!it.tasks.length" class="empty">No tasks yet.</p>
          <form v-if="mayChange" class="incident-add" @submit.prevent="addTask">
            <input v-model="newTask" required maxlength="300" placeholder="Something else to do" aria-label="New task" /><button type="submit" class="secondary" :disabled="busy">Add</button>
          </form>
        </section>

        <section class="card incident-part">
          <h2>Log</h2>
          <form v-if="it.canEdit || it.shared?.notes" class="incident-add" @submit.prevent="write">
            <textarea v-model="note" rows="2" required maxlength="2000" :placeholder="it.shared ? `What ${it.shared.by} should know` : 'What you saw, heard or decided'" aria-label="Note"></textarea><button type="submit" :disabled="busy">Add note</button>
          </form>
          <label v-if="it.canEdit && partners.length" class="check incident-tell"><input v-model="forPartners" type="checkbox" /> {{ partners.map((p) => p.workspaceName).join(', ') }} may read this note</label>
          <ol class="incident-log">
            <li v-for="e in log" :key="e.id" :class="e.kind">
              <time :datetime="e.at" :title="when(e.at)">{{ clock(e.at) }}</time>
              <span><span class="incident-said">{{ e.text }}</span> <small class="hint">{{ [e.by || (e.from ? '' : 'by itself'), e.from].filter(Boolean).join(', ') }}</small><small v-if="e.shared && e.kind === 'note' && it.shares?.length" class="pill shared">partners see it</small></span>
            </li>
          </ol>
        </section>
      </div>

      <div>
        <IncidentShares v-if="it.shares && (it.canEdit || it.shares.length)" :incident="it" :now="now" @changed="load" />
        <section class="card incident-part">
          <h2>Times</h2>
          <ol class="incident-times">
            <li class="on"><span>First known</span><strong :title="when(it.startedAt)">{{ clock(it.startedAt) }}</strong></li>
            <li v-for="t in TIMES" :key="t.key" :class="{ on: it[t.at] }">
              <span>{{ t.name }}<small v-if="it[t.at]" class="hint"> after {{ lasted(it.startedAt, it[t.at]!) }}</small></span>
              <button v-if="it[t.at] && mayChange" type="button" class="link" :title="`${when(it[t.at])}. Click to correct it.`" @click="setTime(t.key, t.name, it[t.at])">{{ clock(it[t.at]!) }}</button>
              <strong v-else-if="it[t.at]">{{ clock(it[t.at]!) }}</strong>
              <span v-else-if="mayChange" class="incident-do">
                <button type="button" class="secondary small" :disabled="busy" @click="mark(t.key)">Now</button>
                <button type="button" class="link" :disabled="busy" @click="setTime(t.key, t.name)">Earlier</button>
              </span>
            </li>
          </ol>
          <p v-if="open" class="hint">Going on for {{ lasted(it.startedAt, now) }}.</p>
        </section>

        <section class="card incident-part">
          <div class="incident-head">
            <h2>Where</h2>
            <button v-if="mayChange" type="button" class="secondary small" :aria-pressed="placing" @click="placing = !placing">{{ placing ? 'Cancel' : it.lat === undefined ? 'Set position' : 'Move' }}</button>
          </div>
          <p v-if="placing" class="hint">Click the map where it is.</p>
          <IncidentMap :key="it.id" :incident="it" :placing="placing" :uses="inEffect.map((a) => a.deviceId ?? '')" @place="place" />
          <p class="incident-labels">
            <RouterLink v-if="it.resourceId" :to="{ path: '/devices', query: { device: it.resourceId } }">{{ it.resourceName }}</RouterLink><template v-else>{{ it.resourceName }}</template>
            <span v-for="(v, k) in it.labels" :key="k" class="tag">{{ k }}={{ v }}</span>
          </p>
          <p v-if="it.alarm" class="hint">
            From the <RouterLink to="/alarms">alarm</RouterLink> {{ it.alarm.ruleName }} on {{ it.alarm.resourceName }}, raised {{ clock(it.alarm.raisedAt) }}{{ it.alarm.clearedAt ? ` and cleared ${clock(it.alarm.clearedAt)}` : ', still on' }}.
          </p>
        </section>

        <section v-if="cameras.length" class="card incident-part">
          <h2>Cameras</h2>
          <div class="incident-cameras">
            <CameraWidget :device-ids="cameras.map((c) => c.id)" :names="Object.fromEntries(cameras.map((c) => [c.id, c.name]))" timezone="" :tick="tick" :editing="false" :many="cameras.length > 1" />
          </div>
          <p class="hint"><RouterLink v-for="c in cameras" :key="c.id" class="incident-watch" :to="{ path: '/cameras', query: { device: c.id } }">Watch {{ c.name }}</RouterLink></p>
        </section>
      </div>
    </div>

    <RespondModal v-if="using !== null" :incident="it" :plan="using || undefined" @close="using = null" @sent="((using = null), load())" />
    <IncidentForm v-if="correcting" :incident="it" @close="correcting = false" @saved="((correcting = false), load())" />
    <Modal v-if="closing" title="Close the incident?" v-model:error="closeError" @close="closing = false">
      <form class="ask" @submit.prevent="close">
        <p v-if="inEffect.length">
          This takes back what it did on {{ [...new Set(inEffect.map((a) => a.deviceName))].join(', ') }}: messages come down, and signals go back to their schedule.
        </p>
        <p v-if="undone" class="hint">{{ undone === 1 ? 'One task is' : `${undone} tasks are` }} not done.</p>
        <label>Outcome <select v-model="end.outcome"><option v-for="[k, t] in OUTCOMES" :key="k" :value="k">{{ t }}</option></select></label>
        <label>Note <textarea v-model="end.note" rows="3" maxlength="2000" placeholder="Optional"></textarea></label>
        <div class="modal-foot">
          <button type="button" class="secondary" @click="closing = false">Cancel</button>
          <button type="submit" :disabled="busy">Close incident</button>
        </div>
      </form>
    </Modal>
  </template>
</template>
