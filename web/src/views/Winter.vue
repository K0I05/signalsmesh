<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type WinterRoute } from '../api'
import { useWorkspace } from '../composables'
import { says } from '../winter'
import { hasChildren, hasRole, nameOf } from '../workspace'
import PageHead from '../components/PageHead.vue'
import WinterGuide from '../components/WinterGuide.vue'
import WinterPlan from '../components/WinterPlan.vue'
import WinterSetup from '../components/WinterSetup.vue'

// When to plow and salt each route, and what was done.
const route = useRoute()
const router = useRouter()
const list = ref<WinterRoute[]>([])
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  list.value = await api.winterRoutes(ws)
})
const timer = setInterval(() => !document.hidden && reload(), 60_000)
onUnmounted(() => clearInterval(timer))

const LEVEL = { bad: 0, warn: 1, good: 2 }
const rows = computed(() => list.value.map((r) => ({ r, says: says(r), next: r.options?.find((o) => o.key === 'advised')?.acts[0]?.at ?? '9', none: r.options?.find((o) => o.key === 'nothing') }))
  .sort((a, b) => (a.says ? LEVEL[a.says.level] : 3) - (b.says ? LEVEL[b.says.level] : 3) || a.next.localeCompare(b.next) || a.r.name.localeCompare(b.r.name, undefined, { numeric: true })))
const id = computed(() => (typeof route.query.route === 'string' ? route.query.route : ''))
const one = computed(() => list.value.find((r) => r.id === id.value))
const adding = ref(false)
const editing = ref(false)
const guide = ref('') // the workspace whose guide is open
const bump = ref(0)
function saved(route: string) {
  adding.value = editing.value = false
  bump.value++
  reload()
  if (route !== id.value) router.push({ query: { route } })
}
</script>

<template>
  <template v-if="id">
    <p class="winter-back"><RouterLink to="/winter">‹ All routes</RouterLink></p>
    <PageHead :title="one?.name ?? 'Route'">
      <template v-if="one" #actions>
        <button type="button" class="secondary" @click="guide = one.workspaceId">Salt guide</button>
        <button v-if="hasRole(one.workspaceId, 'editor')" type="button" class="secondary" @click="editing = true">Settings</button>
      </template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <WinterPlan :key="id" :route="id" :bump="bump" />
    <WinterSetup v-if="editing && one" :workspace="one.workspaceId" :route="one" @close="editing = false" @saved="saved" />
  </template>
  <template v-else>
    <PageHead title="Winter maintenance" scoped>
      When to plow and salt each route, why, and what other choices would lead to. It only advises: you decide.
      <template #actions>
        <button v-if="current" type="button" class="secondary" @click="guide = current">Salt guide</button>
        <button v-if="canEdit" type="button" @click="adding = true">Add route</button>
      </template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <table v-if="rows.length" class="card">
      <thead><tr><th>Route</th><th>Advice</th><th class="n opt" title="Hours in the next 24 that the route is not as it should be, on average over its length">Bad hours as advised</th><th class="n opt">If nothing is done</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
      <tbody>
        <tr v-for="{ r, says: s, none } in rows" :key="r.id" class="clickable" @click="router.push({ query: { route: r.id } })">
          <td><RouterLink class="name" :to="{ query: { route: r.id } }" @click.stop>{{ r.name }}</RouterLink><small v-if="r.km" class="sub">{{ r.km }} km, {{ r.setup?.lanes }} {{ r.setup?.lanes === 1 ? 'lane' : 'lanes' }}</small></td>
          <td><span class="winter-says"><i class="stretch-dot" :class="s?.level"></i><span>{{ s?.title ?? (r.problem ? 'No plan' : r.setup?.enabled ? 'The first plan is on its way' : 'Switched off') }}<small v-if="s || r.problem" class="sub">{{ s?.text ?? r.problem }}</small></span></span></td>
          <td class="n opt">{{ r.options?.find((o) => o.key === 'advised')?.bad.toFixed(1) }}</td><td class="n opt">{{ none?.bad.toFixed(1) }}</td>
          <td v-if="hasChildren" class="opt">{{ nameOf(r.workspaceId) }}</td>
        </tr>
      </tbody>
    </table>
    <p v-else-if="!ready" class="empty">Loading…</p>
    <section v-else class="card start">
      <h2>Know when to send the trucks</h2>
      <p>For each plow and salt route the server says when the next round should leave, what to spread, how much, and why. It compares that with leaving now, waiting, only plowing or doing nothing, and keeps a record of the advice and of what the trucks did.</p>
      <p>It needs roads that are forecast stretch by stretch: see <RouterLink to="/roads">Road forecast</RouterLink>.</p>
      <button v-if="canEdit" type="button" @click="adding = true">Add the first route</button>
      <p v-else class="hint">An editor of this workspace can add routes.</p>
    </section>
    <WinterSetup v-if="adding" :workspace="current" @close="adding = false" @saved="saved" />
  </template>
  <WinterGuide v-if="guide" :workspace="guide" @close="((guide = ''), bump++, reload())" />
</template>
