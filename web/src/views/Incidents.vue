<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Alarm, type Incident, type ResponsePlan } from '../api'
import { clock } from '../approval'
import { countIncidents } from '../attention'
import { useWorkspace, when } from '../composables'
import { confirm } from '../dialogs'
import { OUTCOMES, kindName, lasted, severityClass } from '../incident'
import { debounce, useLive } from '../live'
import { hasChildren, nameOf } from '../workspace'
import IncidentForm from '../components/IncidentForm.vue'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import PlanEditor from '../components/PlanEditor.vue'

const LIMIT = 500
const VIEWS = { open: 'Open', closed: 'Closed', plans: 'Response plans' }
type View = keyof typeof VIEWS
const route = useRoute()
const router = useRouter()
const view = computed<View>({
  get: () => (String(route.query.view) in VIEWS ? (route.query.view as View) : 'open'),
  set: (v) => router.replace({ query: v === 'open' ? {} : { view: v } }),
})
const list = ref<Incident[]>([])
const plans = ref<ResponsePlan[]>([])
const loaded = ref(false)
const now = ref(Date.now())
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  const v = view.value
  if (v === 'plans') plans.value = await api.responsePlans(ws)
  else {
    const got = await api.incidents(ws, v === 'closed', LIMIT)
    if (v !== view.value || ws !== current.value) return
    list.value = got
  }
  now.value = Date.now()
  loaded.value = true
  countIncidents()
})
watch(view, () => ((list.value = []), (loaded.value = false), reload()))
const soon = debounce(reload, 300)
useLive(computed(() => (view.value === 'plans' ? [] : list.value.map((i) => i.id))), (c) => c.k === 'incident' && soon(), soon)
// Those that someone else opens show up here.
const timer = setInterval(() => !document.hidden && view.value === 'open' && !adding.value && reload(), 15000)
onUnmounted(() => clearInterval(timer))

const search = ref('')
const found = computed(() => {
  const q = search.value.trim().toLowerCase()
  return list.value.filter((i) => !q || `${i.number} ${i.title} ${kindName(i.kind)} ${i.location} ${i.lanes} ${i.sharedBy ?? ''}`.toLowerCase().includes(q))
})
const stage = (i: Incident) =>
  i.clearedAt ? 'scene cleared' : i.lanesOpenAt ? 'lanes open' : i.respondedAt ? 'responders on scene' : i.confirmedAt ? 'confirmed' : 'not confirmed'
const outcome = (i: Incident) => OUTCOMES.find(([k]) => k === i.outcome)?.[1].split(' of')[0] ?? ''

// ---- Opening one, also from an alarm (?alarm=) ----
const adding = ref(false)
const alarm = ref<Alarm>()
watch(ready, async () => {
  const id = route.query.alarm
  if (!id || !current.value) return
  alarm.value = (await api.alarms(current.value, { open: false, below: true, limit: 1000 }).catch(() => [])).find((a) => a.id === id)
  if (alarm.value) adding.value = true
  else error.value = 'This alarm is not in the picked workspace.'
})
function close() {
  adding.value = false
  alarm.value = undefined
  if (route.query.alarm) router.replace({ query: {} })
}

// ---- Plans ----
const editing = ref<ResponsePlan | null>(null)
const making = ref(false)
const fits = (p: ResponsePlan) =>
  `${p.spec.kinds?.length ? p.spec.kinds.map(kindName).join(', ') : 'Any kind'}${p.spec.from && p.spec.from !== 'minor' ? `, ${p.spec.from}${p.spec.from === 'major' ? '' : ' or worse'}` : ''}`
const does = (p: ResponsePlan) =>
  [[p.spec.actions?.length, 'action'], [p.spec.tasks?.length, 'task'], [p.spec.contacts?.length, 'call']].filter(([n]) => n).map(([n, w]) => `${n} ${w}${n === 1 ? '' : 's'}`).join(', ')
const toggle = (p: ResponsePlan) => attempt(() => api.savePlan(current.value, { ...p, enabled: !p.enabled }), p.enabled ? `Paused ${p.name}` : `Resumed ${p.name}`)
async function remove(p: ResponsePlan) {
  if (await confirm(`Delete the plan ${p.name}?`, { text: 'Incidents that used it keep what they took from it.' })) await attempt(() => api.deletePlan(p.id), `Deleted ${p.name}`)
}
</script>

<template>
  <PageHead title="Incidents" scoped>
    One record for each event: what happened, what was sent to signs, signals and cameras, who was called, and when.
    <template v-if="canEdit" #actions>
      <button v-if="view === 'plans'" @click="making = true">New plan</button>
      <button v-else @click="adding = true">New incident</button>
    </template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="tabs" role="tablist">
    <button v-for="(title, v) in VIEWS" :key="v" type="button" role="tab" :aria-selected="view === v" @click="view = v">{{ title }}</button>
  </div>

  <template v-if="view === 'plans'">
    <p class="hint">
      A plan prepares the messages, timing plans, camera positions, tasks and calls for one kind of incident. Nothing is sent until someone looks at it and sends it.
      Incidents can also use the plans of the workspaces above theirs.
    </p>
    <table class="card">
      <thead><tr><th>Plan</th><th>Suggested for</th><th class="opt">Has</th><th></th></tr></thead>
      <tbody>
        <tr v-for="p in plans" :key="p.id">
          <td>{{ p.name }} <span v-if="!p.enabled" class="pill paused">paused</span><div v-if="p.spec.about" class="hint">{{ p.spec.about }}</div></td>
          <td>{{ fits(p) }}</td>
          <td class="opt">{{ does(p) }}</td>
          <td class="actions">
            <template v-if="canEdit">
              <button class="small" @click="editing = p">Edit</button>
              <button class="small" @click="toggle(p)">{{ p.enabled ? 'Pause' : 'Resume' }}</button>
              <button class="danger small" @click="remove(p)">Delete</button>
            </template>
          </td>
        </tr>
        <tr v-if="!plans.length">
          <td colspan="4" class="empty">
            <template v-if="!loaded">Loading…</template>
            <template v-else>No plans yet. The highway corridor <RouterLink to="/packs">starter pack</RouterLink> has some to begin with.</template>
          </td>
        </tr>
      </tbody>
    </table>
    <InsideHint v-if="ready && !plans.length" />
  </template>

  <template v-else>
    <div v-if="list.length > 5" class="toolbar"><input v-model="search" type="search" placeholder="Search by number, title or place" aria-label="Search incidents" /></div>
    <table class="card">
      <thead>
        <tr>
          <th class="n">No.</th><th>Incident</th><th>Severity</th><th class="opt">{{ view === 'open' ? 'Stage' : 'Outcome' }}</th><th>{{ view === 'open' ? 'Going on for' : 'Closed' }}</th>
          <th class="opt">{{ view === 'open' ? 'In effect' : 'Lanes open after' }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="i in found" :key="i.id">
          <td class="n">{{ i.number }}</td>
          <td>
            <RouterLink class="name" :to="`/incidents/${i.id}`">{{ i.title }}</RouterLink>
            <div class="hint">{{ [kindName(i.kind), i.location, i.lanes, hasChildren && !i.sharedBy ? nameOf(i.workspaceId) : ''].filter(Boolean).join(' · ') }}<span v-if="i.sharedBy" class="pill shared">shared by {{ i.sharedBy }}</span></div>
          </td>
          <td><span class="pill" :class="severityClass(i.severity)">{{ i.severity }}</span></td>
          <td class="opt">{{ view === 'open' ? stage(i) : outcome(i) }}</td>
          <td class="nowrap">
            <span v-if="view === 'open'" :title="when(i.startedAt)">{{ lasted(i.startedAt, now) }}</span>
            <span v-else :title="when(i.closedAt)">{{ clock(i.closedAt!) }}</span>
          </td>
          <td class="opt">{{ i.sharedBy && view === 'open' ? '' : view === 'open' ? (i.active ? `${i.active} device${i.active === 1 ? '' : 's'}` : 'nothing') : i.lanesOpenAt ? lasted(i.startedAt, i.lanesOpenAt) : '' }}</td>
        </tr>
        <tr v-if="!found.length">
          <td colspan="6" class="empty">{{ !loaded ? 'Loading…' : list.length ? 'No incident matches.' : view === 'open' ? 'No open incidents.' : 'No incident has been closed so far.' }}</td>
        </tr>
      </tbody>
    </table>
    <p v-if="list.length === LIMIT" class="hint">Only the newest {{ LIMIT }} are listed.</p>
  </template>

  <IncidentForm v-if="adding" :alarm="alarm" @close="close" @saved="(i) => router.push(`/incidents/${i.id}`)" />
  <PlanEditor v-if="making || editing" :plan="editing ?? undefined" @close="((making = false), (editing = null))" @saved="((making = false), (editing = null), reload())" />
</template>
