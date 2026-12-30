<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, type BuildingOptions, type BuildingSettings, type Tenant, type Tenants } from '../api'
import { amount, dayName, kwh, money } from '../building'
import { percent } from '../widgets/format'
import TenantEdit from './TenantEdit.vue'

// Who rents parts of a building, and what each of them uses.
const props = defineProps<{ building: string; workspace: string; setup: BuildingSettings; options: BuildingOptions }>()
const got = ref<Tenants>()
const error = ref('')
let gone = false
async function load() {
  try {
    const x = await api.tenants(props.building)
    if (!gone) (got.value = x), (error.value = '')
  } catch (e) {
    error.value = (e as Error).message
  }
}
watch(() => [props.building, JSON.stringify(props.setup)], load, { immediate: true })
const timer = setInterval(() => !document.hidden && load(), 60_000)
onUnmounted(() => ((gone = true), clearInterval(timer)))

const long: Intl.DateTimeFormatOptions = { year: 'numeric', month: 'short', day: 'numeric' }
const today = new Date().toLocaleDateString('sv')
const former = computed(() => got.value?.items.filter((t) => !t.there && t.ends && t.ends < today) ?? [])
const now = computed(() => got.value?.items.filter((t) => !former.value.includes(t)).sort((a, b) => b.last.used - a.last.used || a.name.localeCompare(b.name, undefined, { numeric: true })) ?? [])
const when = (t: Tenant) => (t.there ? (t.ends ? `until ${dayName(t.ends, long)}` : `since ${dayName(t.starts, long)}`) : `from ${dayName(t.starts, long)}`)
const most = computed(() => Math.max(...now.value.map((t) => t.last.perArea ?? 0), 1e-9))
// What is left over, on the days when every meter had readings.
const rest = computed(() => {
  const w = got.value?.whole
  if (!w?.days) return undefined
  const fuels = props.options.fuels.filter((f) => f.id in w.rest).map((f) => ({ name: f.name, used: w.rest[f.id]! }))
  return { fuels, used: fuels.reduce((a, f) => a + f.used, 0), wrong: fuels.some((f) => f.used < -0.01 * w.used) }
})

const editing = ref<Tenant | 'new'>()
function saved() {
  editing.value = undefined
  load()
}
</script>

<template>
  <p v-if="error" class="error" role="alert">{{ error }}</p>
  <template v-if="got && (got.items.length || got.canEdit)">
    <div class="section-head"><h2>Tenants</h2><button v-if="got.canEdit" type="button" class="link" @click="editing = 'new'">Add a tenant</button></div>
    <p v-if="!got.items.length" class="hint">Does somebody rent a floor and have a meter of their own? Add them here, and they get a page with their own energy and nobody else's.</p>
    <div v-if="now.length">
      <table class="card">
        <thead><tr><th>Tenant</th><th class="n">Energy, {{ got.span }} days</th><th class="n opt">Cost</th><th class="opt" title="A server room or a kitchen needs more than an office">kWh per m²</th><th class="opt">Who sees it</th><th v-if="got.canEdit"></th></tr></thead>
        <tbody>
          <tr v-for="t in now" :key="t.id">
            <td><RouterLink class="name" :to="{ path: '/buildings', query: { tenancy: t.id } }">{{ t.name }}</RouterLink><small class="sub">{{ [t.place, t.area ? `${amount(t.area)} m²` : '', when(t)].filter(Boolean).join(', ') }}</small></td>
            <template v-if="t.last.days">
              <td class="n">{{ kwh(t.last.used) }}<small v-if="t.last.days < got.span" class="sub">of {{ t.last.days }} days</small></td>
              <td class="n opt">{{ t.last.cost === undefined ? '' : money(t.last.cost, setup.currency) }}</td>
              <td class="opt build-line-up"><template v-if="t.last.perArea !== undefined"><span class="build-bar"><i :style="{ width: `${(t.last.perArea / most) * 100}%` }"></i></span><span class="build-of">{{ amount(t.last.perArea * t.last.days) }}</span></template><small v-else class="sub">no floor area</small></td>
            </template>
            <template v-else><td class="n"><small class="sub">{{ t.meters.length ? 'no whole day yet' : 'no meter' }}</small></td><td class="opt"></td><td class="opt"></td></template>
            <td class="opt">{{ t.workspace || '' }}<small v-if="!t.workspace" class="sub">only this workspace</small></td>
            <td v-if="got.canEdit" class="n"><button type="button" class="link" :aria-label="`Edit ${t.name}`" @click="editing = t">Edit</button></td>
          </tr>
          <tr v-if="rest && !rest.wrong">
            <td>Everything else<small class="sub">Lifts, corridors, shared heating and cooling, empty floors</small></td>
            <td class="n">{{ kwh(rest.used) }}<small class="sub">{{ percent(rest.used, got.whole.used) }}{{ got.whole.days < got.span ? ` of ${got.whole.days} days` : ' of the building' }}</small></td><td class="opt" colspan="2"><small v-if="rest.fuels.length > 1" class="sub">{{ rest.fuels.map((f) => `${f.name} ${kwh(f.used)}`).join(', ') }}</small></td><td class="opt"></td><td v-if="got.canEdit"></td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="rest?.wrong" class="hint">The tenants' meters count more than those of the whole building. One of them is wrong, or it is not behind a meter of the building.</p>
    <p v-if="now.length" class="hint">A tenant sees its own page: what it used on its own days, at your prices. It sees no other tenant, not what the building uses and none of your devices.</p>
    <details v-if="former.length" class="tenants-former"><summary>Former tenants ({{ former.length }})</summary>
      <ul><li v-for="t in former" :key="t.id"><RouterLink :to="{ path: '/buildings', query: { tenancy: t.id } }">{{ t.name }}</RouterLink>, {{ dayName(t.starts, long) }} to {{ dayName(t.ends!, long) }}{{ t.place ? `, ${t.place}` : '' }} <button v-if="got.canEdit" type="button" class="link" @click="editing = t">Edit</button></li></ul>
    </details>
    <TenantEdit v-if="editing" :building="building" :tenant="editing === 'new' ? undefined : editing" :workspace="workspace" :fuels="options.fuels" @close="editing = undefined" @saved="saved" />
  </template>
</template>
