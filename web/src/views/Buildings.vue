<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Building, type BuildingOptions, type TenancyItem } from '../api'
import { against, amount, carbon, dayName, kwh, money, says, signed } from '../building'
import { useWorkspace } from '../composables'
import { hasChildren, hasRole, nameOf } from '../workspace'
import BuildingPanel from '../components/BuildingPanel.vue'
import BuildingSetup from '../components/BuildingSetup.vue'
import PageHead from '../components/PageHead.vue'
import TenancyPanel from '../components/TenancyPanel.vue'

// All buildings side by side, one of them, or what somebody rents in one.
const route = useRoute()
const router = useRouter()
const list = ref<Building[]>()
const rented = ref<TenancyItem[]>([])
const span = ref(30)
const options = ref<BuildingOptions>()
let run = 0
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const [got, rents] = await Promise.all([api.buildings(ws), api.tenancies(ws)])
  if (mine !== run) return
  rented.value = rents
  list.value = got.items
  span.value = got.span
})
onMounted(async () => {
  try {
    options.value = await api.buildingOptions()
  } catch (e) {
    error.value = (e as Error).message
  }
})
const timer = setInterval(() => !document.hidden && reload(), 60_000)
onUnmounted(() => clearInterval(timer))

// The figures to compare by. Without one a building comes last.
const BY = {
  lost: { name: 'Lost while closed', of: (b: Building) => b.last.lostCost ?? (b.last.lost ? b.last.lost / 1e6 : 0) },
  area: { name: 'Energy per m²', of: (b: Building) => b.last.perArea },
  cost: { name: 'Cost', of: (b: Building) => b.last.cost },
  carbon: { name: 'Carbon', of: (b: Building) => b.last.carbon },
  usual: { name: 'Against usual', of: against },
}
const by = ref<keyof typeof BY>('lost')
const type = ref('')
const types = computed(() => (options.value?.types ?? []).filter((t) => list.value?.some((b) => b.setup?.type === t.id)))
const typeName = (b: Building) => options.value?.types.find((t) => t.id === b.setup?.type)?.name ?? ''
const rows = computed(() => (list.value ?? []).filter((b) => !type.value || b.setup?.type === type.value)
  .map((b) => ({ b, says: says(b), change: against(b), v: b.last.days ? BY[by.value].of(b) : undefined }))
  .sort((x, y) => (y.v ?? -1e9) - (x.v ?? -1e9) || x.b.name.localeCompare(y.b.name, undefined, { numeric: true })))
const most = computed(() => Math.max(...rows.value.map((r) => r.b.last.perArea ?? 0), 1e-9))
// Sums only make sense in one currency.
const total = computed(() => {
  const all = rows.value.map((r) => r.b).filter((b) => b.last.days)
  const currency = all.find((b) => b.last.cost !== undefined)?.setup?.currency
  const priced = all.filter((b) => b.last.cost !== undefined && b.setup?.currency === currency)
  return { currency, some: priced.length, of: all.length, cost: priced.reduce((a, b) => a + b.last.cost!, 0), lost: priced.reduce((a, b) => a + (b.last.lostCost ?? 0), 0),
    used: all.reduce((a, b) => a + b.last.used, 0), carbon: all.reduce((a, b) => a + (b.last.carbon ?? 0), 0), wrong: rows.value.filter((r) => r.b.running.length).length }
})

const id = computed(() => (typeof route.query.building === 'string' ? route.query.building : ''))
const tenancy = computed(() => (typeof route.query.tenancy === 'string' ? route.query.tenancy : ''))
const one = computed(() => list.value?.find((b) => b.id === id.value))
const adding = ref(false)
const editing = ref(false)
const bump = ref(0)
function saved(building: string) {
  adding.value = editing.value = false
  bump.value++
  reload()
  if (building !== id.value) router.push({ query: { building } })
}
</script>

<template>
  <template v-if="tenancy">
    <p class="winter-back"><RouterLink to="/buildings">‹ All buildings</RouterLink></p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <TenancyPanel v-if="options" :key="tenancy" :tenancy="tenancy" :fuels="options.fuels" />
  </template>
  <template v-else-if="id">
    <p class="winter-back"><RouterLink to="/buildings">‹ All buildings</RouterLink></p>
    <PageHead :title="one?.name ?? 'Building'">
      <template v-if="one">{{ typeName(one) }}{{ one.setup?.area ? `, ${amount(one.setup.area)} m²` : '' }}</template>
      <template v-if="one && options && hasRole(one.workspaceId, 'editor')" #actions><button type="button" class="secondary" @click="editing = true">Settings</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <BuildingPanel v-if="options" :key="id" :building="id" :options="options" :bump="bump" />
    <BuildingSetup v-if="editing && one && options" :workspace="one.workspaceId" :building="one" :options="options" @close="editing = false" @saved="saved" />
  </template>
  <template v-else>
    <PageHead title="Buildings" scoped>
      What runs although nobody is there, what the energy costs, and how the buildings compare.
      <template v-if="canEdit" #actions><button type="button" :disabled="!options" @click="adding = true">Add building</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <template v-if="list?.length">
      <div v-if="total.of" class="field-facts">
        <div class="card"><small>Running while closed, now</small><strong :class="{ 'build-bad': total.wrong }">{{ total.wrong }} of {{ rows.length }}</strong><span>{{ total.wrong ? 'buildings have equipment on' : 'Nothing runs that should rest' }}</span></div>
        <div v-if="total.some" class="card"><small>Lost while closed, {{ span }} days</small><strong>{{ money(total.lost, total.currency) }}</strong><span>of {{ money(total.cost, total.currency) }} for energy{{ total.some < total.of ? `, in ${total.some} of ${total.of} buildings` : '' }}</span></div>
        <div class="card"><small>Energy, {{ span }} days</small><strong>{{ kwh(total.used) }}</strong><span>All fuels together</span></div>
        <div v-if="total.carbon" class="card"><small>Carbon, {{ span }} days</small><strong>{{ carbon(total.carbon) }}</strong><span>CO₂ equivalent</span></div>
      </div>
      <div class="toolbar">
        <label class="bare">Sort by <select v-model="by"><option v-for="(x, k) in BY" :key="k" :value="k">{{ x.name }}</option></select></label>
        <label v-if="types.length > 1" class="bare">Kind <select v-model="type"><option value="">All</option><option v-for="t in types" :key="t.id" :value="t.id">{{ t.name }}</option></select></label>
      </div>
      <table class="card">
        <thead><tr><th>Building</th><th>Now</th><th class="n" title="By equipment that ran although the building was closed">Lost while closed</th><th class="opt" title="Compare buildings of the same kind">kWh per m²</th><th class="n opt">Cost</th><th class="n opt">CO₂e</th><th class="n opt" title="Against what this building used before, in the same weather">Against usual</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
        <tbody>
          <tr v-for="{ b, says: s, change } in rows" :key="b.id" class="clickable" @click="router.push({ query: { building: b.id } })">
            <td><RouterLink class="name" :to="{ query: { building: b.id } }" @click.stop>{{ b.name }}</RouterLink><small class="sub">{{ typeName(b) }}{{ b.setup?.area ? `, ${amount(b.setup.area)} m²` : '' }}</small></td>
            <td><span class="winter-says"><i class="stretch-dot" :class="s.level"></i><span>{{ s.title }}<small class="sub">{{ s.text }}</small></span></span></td>
            <template v-if="b.last.days">
              <td class="n">{{ b.last.lostCost === undefined ? kwh(b.last.lost) : money(b.last.lostCost, b.setup?.currency) }}<small v-if="b.last.lostCost !== undefined" class="sub">{{ kwh(b.last.lost) }}</small></td>
              <td class="opt build-line-up"><span v-if="b.last.perArea !== undefined" class="build-bar"><i :style="{ width: `${(b.last.perArea / most) * 100}%` }"></i></span><span v-if="b.last.perArea !== undefined" class="build-of">{{ amount(b.last.perArea * span) }}</span><small v-else class="sub">no floor area</small></td>
              <td class="n opt">{{ b.last.cost === undefined ? '' : money(b.last.cost, b.setup?.currency) }}</td>
              <td class="n opt build-line-up">{{ b.last.carbon === undefined ? '' : carbon(b.last.carbon) }}</td>
              <td class="n opt"><span v-if="change !== undefined" :class="{ 'build-bad': b.change?.clear && change > 0, 'build-good': b.change?.clear && change < 0 }">{{ signed(change) }}</span></td>
            </template>
            <template v-else><td></td><td class="opt" colspan="4"><small class="sub">{{ b.pending ? 'Its past is being worked out.' : 'No whole day with readings of its meters yet' }}</small></td></template>
            <td v-if="hasChildren" class="opt">{{ nameOf(b.workspaceId) }}</td>
          </tr>
        </tbody>
      </table>
      <p class="hint">Figures are for the last {{ span }} whole days. Lost is what equipment used while its building was closed, except when it kept the building from getting too cold or too warm.</p>
    </template>
    <p v-else-if="!ready" class="empty">Loading…</p>
    <section v-else-if="!rented.length" class="card start">
      <h2>Find the heating that runs all weekend</h2>
      <p>Say when a town hall, an arena or a library is open, and which equipment should rest when it is not. The server compares both all the time: it says what runs although nobody is there, since when, what that costs and which schedule is wrong.</p>
      <p>With the meters added, it compares your buildings by floor area, cost and carbon, and each one with its own past in the same weather. It only watches: it switches nothing off.</p>
      <button v-if="canEdit" type="button" :disabled="!options" @click="adding = true">Add the first building</button>
      <p v-else class="hint">An editor of this workspace can add buildings.</p>
    </section>
    <template v-if="rented.length">
      <h2>{{ list?.length ? 'Rented in other buildings' : 'What you rent' }}</h2>
      <table class="card">
        <thead><tr><th>Tenant</th><th>Building</th><th class="opt">Where</th><th class="opt">Since</th></tr></thead>
        <tbody>
          <tr v-for="t in rented" :key="t.id" class="clickable" @click="router.push({ query: { tenancy: t.id } })">
            <td><RouterLink class="name" :to="{ query: { tenancy: t.id } }" @click.stop>{{ t.name }}</RouterLink></td><td>{{ t.building }}</td><td class="opt">{{ t.place }}</td>
            <td class="opt">{{ dayName(t.starts, { year: 'numeric', month: 'short', day: 'numeric' }) }}<small v-if="t.ends" class="sub">until {{ dayName(t.ends, { year: 'numeric', month: 'short', day: 'numeric' }) }}</small></td>
          </tr>
        </tbody>
      </table>
      <p class="hint">What you used on your own days. The rest of the building stays with the people who run it.</p>
    </template>
    <BuildingSetup v-if="adding && options" :workspace="current" :options="options" @close="adding = false" @saved="saved" />
  </template>
</template>
