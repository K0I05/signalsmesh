<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type Approval } from '../api'
import { STATUS, readings, says } from '../approval'
import { countApprovals } from '../attention'
import { useWorkspace, when } from '../composables'
import { debounce, useLive } from '../live'
import { ago } from '../widgets/format'
import { hasChildren, scope } from '../workspace'
import ApprovalCard from '../components/ApprovalCard.vue'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'

const LIMIT = 200
const view = ref<'pending' | 'history'>('pending')
const list = ref<Approval[]>([])
const devices = ref<string[]>([])
const get = (ws: string) => api.approvals(ws, { pending: view.value === 'pending', below: true, limit: LIMIT })
const { workspaces, current, error, ready, reload } = useWorkspace(async (ws) => {
  list.value = await get(ws)
  countApprovals()
  devices.value = (await api.listDevices().catch(() => [])).filter((d) => scope.value.has(d.ownerWorkspace)).map((d) => d.id)
})
watch(view, () => ((list.value = []), reload()))

// New proposals, answers and how the commands went show up by themselves.
async function refresh() {
  const [ws, v] = [current.value, view.value]
  if (!ws) return
  const got = await get(ws).catch(() => null)
  if (got && ws === current.value && v === view.value) list.value = got
  countApprovals()
}
const soon = debounce(refresh, 300)
useLive(computed(() => devices.value), (c) => (c.k === 'approval' || (c.k === 'command' && view.value === 'history')) && soon(), soon)
const timer = setInterval(() => !document.hidden && refresh(), 20000)
onUnmounted(() => clearInterval(timer))

const place = (a: Approval) => (hasChildren.value ? workspaces.value.find((w) => w.id === a.workspaceId)?.name : undefined)
const past = computed(() => list.value.filter((a) => a.status !== 'pending'))
const problem = (c: Approval['commands'][number]) => c.error || (c.result as { error?: string } | null)?.error
const target = (a: Approval, id: string) => a.targets.find((t) => t.id === id)?.name ?? 'device'
</script>

<template>
  <PageHead title="Approvals" scoped>
    What automations would like to do, for a person to decide. Nothing is sent until someone approves it, and a proposal goes away by itself when it is no longer needed.
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="view === 'pending'" @click="view = 'pending'">Waiting</button>
    <button type="button" role="tab" :aria-selected="view === 'history'" @click="view = 'history'">History</button>
  </div>

  <template v-if="view === 'pending'">
    <div class="approvals" aria-live="polite"><ApprovalCard v-for="a in list" :key="a.id" :approval="a" :where="place(a)" @done="refresh" /></div>
    <p v-if="!list.length" class="card empty pad">{{ ready ? 'Nothing waits for approval.' : 'Loading…' }}</p>
    <InsideHint v-if="ready && !list.length" />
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
            <span class="pill" :class="{ approved: 'done', rejected: 'failed' }[a.status as string]">{{ STATUS[a.status] }}</span>
            <div v-if="a.decidedBy" class="hint">by {{ a.decidedBy }}, <span :title="when(a.decidedAt)">{{ ago(a.decidedAt!) }}</span></div>
            <div v-if="a.reason" class="hint">{{ a.reason }}</div>
          </td>
          <td>
            <div v-for="c in a.commands" :key="c.id">
              <span class="pill" :class="c.status">{{ c.status }}</span> <span v-if="a.targets.length > 1" class="hint">{{ target(a, c.deviceId) }}</span>
              <div v-if="problem(c)" class="error">{{ problem(c) }}</div>
            </div>
          </td>
        </tr>
        <tr v-if="!past.length"><td colspan="4" class="empty">{{ ready ? 'Nothing has been decided so far.' : 'Loading…' }}</td></tr>
      </tbody>
    </table>
    <p v-if="list.length === LIMIT" class="hint">Only the newest {{ LIMIT }} are listed.</p>
  </template>
</template>
