<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Approval, type Automatic, type Hold } from '../api'
import { STATUS, clock, readings, says } from '../approval'
import { countApprovals } from '../attention'
import { useWorkspace, when } from '../composables'
import { debounce, useLive } from '../live'
import { ago } from '../widgets/format'
import { hasChildren, scope } from '../workspace'
import ApprovalCard from '../components/ApprovalCard.vue'
import AutomaticList from '../components/AutomaticList.vue'
import HoldList from '../components/HoldList.vue'
import InsideHint from '../components/InsideHint.vue'
import LiveCard from '../components/LiveCard.vue'
import PageHead from '../components/PageHead.vue'

const LIMIT = 200
const VIEWS = { pending: 'Waiting', live: 'Live', history: 'History', automatic: 'Ask first or automatic' }
type View = keyof typeof VIEWS
const route = useRoute()
const router = useRouter()
const view = computed<View>({
  get: () => (String(route.query.view) in VIEWS ? (route.query.view as View) : 'pending'),
  set: (v) => router.replace({ query: v === 'pending' ? {} : { view: v } }),
})
const list = ref<Approval[]>([])
const holds = ref<Hold[]>([])
const automatic = ref<Automatic[]>([])
const devices = ref<string[]>([])
interface Got { list?: Approval[]; holds?: Hold[]; automatic?: Automatic[] }
async function get(ws: string): Promise<Got> {
  if (view.value === 'automatic') return { automatic: await api.automatic(ws) }
  if (view.value !== 'live') return { list: await api.approvals(ws, { pending: view.value === 'pending', below: true, limit: LIMIT }) }
  const [l, h] = await Promise.all([api.approvals(ws, { live: true, below: true, limit: LIMIT }), api.holds(ws)])
  return { list: l, holds: h }
}
const show = (g: Got) => ([list.value, holds.value, automatic.value] = [g.list ?? [], g.holds ?? [], g.automatic ?? []])
const loaded = ref(false) // this view, so that an empty one is really empty
const { workspaces, current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const v = view.value
  const got = await get(ws)
  if (v !== view.value) return
  show(got)
  loaded.value = true
  countApprovals()
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => scope.value.has(d.ownerWorkspace)).map((d) => d.id)
})
watch(view, () => (show({}), (loaded.value = false), reload()))

// New proposals, answers and how the commands went show up by themselves.
async function refresh() {
  const [ws, v] = [current.value, view.value]
  if (!ws) return
  const got = await get(ws).catch(() => null)
  if (got && ws === current.value && v === view.value) show(got)
  countApprovals()
}
const soon = debounce(refresh, 300)
useLive(computed(() => devices.value), (c) => (c.k === 'approval' || (c.k === 'command' && ['history', 'live'].includes(view.value))) && soon(), soon)
// What a sign shows is known once it reports, so look more often there.
let ticks = 0
const timer = setInterval(() => !document.hidden && (view.value === 'live' || ++ticks % 4 === 0) && view.value !== 'automatic' && refresh(), 5000)
onUnmounted(() => clearInterval(timer))

const placeOf = (ws: string) => (hasChildren.value ? workspaces.value.find((w) => w.id === ws)?.name : undefined)
const place = (a: Approval) => placeOf(a.workspaceId)
const past = computed(() => list.value.filter((a) => a.status !== 'pending'))
const problem = (c: Approval['commands'][number]) => c.error || (c.result as { error?: string } | null)?.error
const target = (a: Approval, id: string) => a.targets.find((t) => t.id === id)?.name ?? 'device'
</script>

<template>
  <PageHead title="Approvals" scoped>
    What automations and people would like to do, for a person to decide, and what automations did. You choose which ones ask first and which go ahead, and can override either while it is in effect.
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="tabs" role="tablist">
    <button v-for="(title, v) in VIEWS" :key="v" type="button" role="tab" :aria-selected="view === v" @click="view = v">{{ title }}</button>
  </div>

  <template v-if="view === 'pending'">
    <div class="approvals" aria-live="polite"><ApprovalCard v-for="a in list" :key="a.id" :approval="a" :where="place(a)" @done="refresh" /></div>
    <p v-if="!list.length" class="card empty pad">{{ loaded ? 'Nothing waits for approval.' : 'Loading…' }}</p>
    <InsideHint v-if="ready && !list.length" />
  </template>

  <template v-else-if="view === 'live'">
    <HoldList :holds="holds" :can-edit="canEdit" @done="refresh" @error="error = $event" />
    <div class="approvals" aria-live="polite"><LiveCard v-for="a in list" :key="a.id" :approval="a" :where="place(a)" @done="refresh" /></div>
    <p v-if="!list.length" class="card empty pad">{{ loaded ? 'Nothing that was sent is in effect and can be taken back.' : 'Loading…' }}</p>
    <p class="hint">Queue, stopped vehicle and wrong-way warnings come from the edge node. They are not listed here, and are paused on their own device.</p>
  </template>

  <template v-else-if="view === 'automatic'">
    <AutomaticList :list="automatic" :place="placeOf" @done="refresh" />
    <p v-if="!automatic.length" class="card empty pad">{{ loaded ? 'No automation asks for approval. A command step does when “Send it only after someone approves it” is on.' : 'Loading…' }}</p>
  </template>

  <template v-else>
    <table class="card">
      <thead><tr><th>Proposed</th><th>Action</th><th>Answer</th><th>Result</th></tr></thead>
      <tbody>
        <tr v-for="a in past" :key="a.id">
          <td class="nowrap"><span :title="when(a.createdAt)">{{ ago(a.createdAt) }}</span><div v-if="place(a)" class="hint">{{ place(a) }}</div></td>
          <td>
            <strong>{{ says(a.command, a.sentParams ?? a.params) }}</strong>
            <div v-if="a.sentParams && says(a.command, a.sentParams) !== says(a.command, a.params)" class="hint">Proposed: {{ says(a.command, a.params) }}</div>
            <div class="hint">{{ [a.automationName, a.note || a.resourceName, ...readings(a.values)].join(' · ') }}</div>
            <div class="hint">To {{ a.targets.map((t) => t.name).join(', ') }}</div>
          </td>
          <td>
            <span class="pill" :class="{ approved: 'done', sent: 'done', rejected: 'failed' }[a.status as string]">{{ STATUS[a.status] }}</span>
            <div v-if="a.askedBy" class="hint">asked by {{ a.askedBy }}</div>
            <div v-if="a.decidedBy" class="hint">by {{ a.decidedBy }}, <span :title="when(a.decidedAt)">{{ ago(a.decidedAt!) }}</span></div>
            <div v-if="a.reason" class="hint">{{ a.reason }}</div>
            <div v-if="a.endedAt" class="hint">
              {{ a.endedBy ? `Overridden by ${a.endedBy}` : 'Ended' }} at {{ clock(a.endedAt) }}{{ a.endReason ? `: ${a.endReason}` : '' }}
            </div>
          </td>
          <td>
            <div v-for="c in a.commands" :key="c.id">
              <span class="pill" :class="c.status">{{ c.status }}</span> <span v-if="a.targets.length > 1" class="hint">{{ target(a, c.deviceId) }}</span>
              <div v-if="problem(c)" class="error">{{ problem(c) }}</div>
            </div>
          </td>
        </tr>
        <tr v-if="!past.length"><td colspan="4" class="empty">{{ loaded ? 'Nothing has been decided so far.' : 'Loading…' }}</td></tr>
      </tbody>
    </table>
    <p v-if="list.length === LIMIT" class="hint">Only the newest {{ LIMIT }} are listed.</p>
  </template>
</template>
