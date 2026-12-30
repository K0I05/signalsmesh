<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type AlertPlace, type WeatherAlert, type WeatherAlerts } from '../api'
import { useWorkspace } from '../composables'
import { LEVELS, keyOf, spell, troubles, wordsOf } from '../weather'
import AlertText from '../components/AlertText.vue'
import Modal from '../components/Modal.vue'
import PageHead from '../components/PageHead.vue'
import WeatherSettings from '../components/WeatherSettings.vue'

const route = useRoute()
const router = useRouter()
const VIEWS = { now: 'In force', settings: 'Settings' }
type View = keyof typeof VIEWS
const view = computed<View>({
  get: () => (route.query.view === 'settings' ? 'settings' : 'now'),
  set: (v) => router.replace({ query: v === 'now' ? {} : { view: v } }),
})
const report = ref<WeatherAlerts>()
const { current, error, canEdit, reload } = useWorkspace(async (ws) => {
  const got = await api.weatherAlerts(ws)
  if (ws === current.value) report.value = got
})
watch(view, () => reload())
const timer = setInterval(() => !document.hidden && view.value === 'now' && reload(), 60_000)
onUnmounted(() => clearInterval(timer))

const search = ref('')
const mine = ref(false)
const words = (a: WeatherAlert) => wordsOf(a, report.value?.language ?? 'en')
// Canada issues an alert for each small area. Here they are one row.
interface Row { key: string; top: WeatherAlert; all: WeatherAlert[]; places: AlertPlace[] }
const rows = computed(() => {
  const by = new Map<string, Row>()
  for (const a of report.value?.items ?? []) {
    const key = [a.source, a.level, words(a).name, words(a).issuer].join('|')
    const row = by.get(key) ?? { key, top: a, all: [], places: [] }
    row.all.push(a)
    for (const p of a.places ?? []) if (!row.places.some((x) => x.id === p.id)) row.places.push(p)
    by.set(key, row)
  }
  const q = search.value.trim().toLowerCase()
  return [...by.values()]
    .filter((r) => (!mine.value || r.places.length) && (!q || r.all.some((a) => `${words(a).name} ${words(a).area} ${words(a).issuer}`.toLowerCase().includes(q)) || r.places.some((p) => p.name.toLowerCase().includes(q))))
    .sort((a, b) => Number(!!b.places.length) - Number(!!a.places.length) || b.top.level - a.top.level)
})
const where = (r: Row) => {
  const names = r.all.map((a) => words(a).area)
  const text = names.slice(0, 3).join('; ')
  return `${text.length > 160 ? `${text.slice(0, 160)}…` : text}${names.length > 3 ? ` and ${names.length - 3} more areas` : ''}`
}
const open = ref<Row>()
const chosen = ref('')
const shown = computed(() => open.value?.all.find((a) => keyOf(a) === chosen.value) ?? open.value?.all[0])
function pick(r: Row) {
  open.value = r
  chosen.value = keyOf(r.all.find((a) => a.places?.length) ?? r.all[0]!)
}
const link = (p: AlertPlace) => (p.kind === 'asset' ? { path: '/assets', query: { asset: p.id } } : { path: '/devices', query: { device: p.id } })
</script>

<template>
  <PageHead title="Weather alerts" scoped>
    Official alerts of government weather services, and which of your roads and devices they touch. They are on the Overview map too.
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="tabs" role="tablist">
    <button v-for="(title, v) in VIEWS" :key="v" type="button" role="tab" :aria-selected="view === v" @click="view = v">{{ title }}</button>
  </div>
  <WeatherSettings v-if="view === 'settings'" :key="current" :workspace="current" />
  <template v-else-if="report">
    <p v-if="!report.available" class="hint">This server does not read weather alerts. Whoever runs it can switch that on.</p>
    <div v-else-if="!report.enabled" class="card wx-empty">
      <p>Weather alerts are not switched on for this workspace yet.</p>
      <button v-if="canEdit" type="button" @click="view = 'settings'">Choose sources and areas</button>
    </div>
    <template v-else>
      <p v-for="t in troubles(report.sources)" :key="t" class="w-caution wx-caution">{{ t }}</p>
      <div class="toolbar">
        <input v-model="search" type="search" placeholder="Search by alert, area or place" aria-label="Search weather alerts" />
        <label class="check"><input v-model="mine" type="checkbox" /> Only what touches my places</label>
      </div>
      <table class="card wx-table">
        <thead><tr><th>Alert</th><th class="opt">Where</th><th>Your places</th><th class="opt">In force</th></tr></thead>
        <tbody>
          <tr v-for="r in rows" :key="r.key">
            <td><span class="pill" :class="`wx-pill-${r.top.level}`">{{ LEVELS[r.top.level] }}</span> <button type="button" class="link name" @click="pick(r)">{{ words(r.top).name }}</button><div class="hint">{{ words(r.top).issuer }}</div></td>
            <td class="opt">{{ where(r) }}</td>
            <td><template v-for="(p, i) in r.places.slice(0, 4)" :key="p.id">{{ i ? ', ' : '' }}<RouterLink :to="link(p)">{{ p.name }}</RouterLink></template><template v-if="r.places.length > 4"> and {{ r.places.length - 4 }} more</template><span v-if="!r.places.length" class="hint">none</span></td>
            <td class="opt">{{ spell(r.top) }}</td>
          </tr>
          <tr v-if="!rows.length"><td colspan="4" class="empty">{{ report.items.length ? 'No alert matches.' : 'None of the alerts that you chose is in force now.' }}</td></tr>
        </tbody>
      </table>
      <p v-for="s in report.sources" :key="s.id" class="hint"><a :href="s.creditUrl" target="_blank" rel="noopener">{{ s.credit }}</a>. For what is official, see <a :href="s.page" target="_blank" rel="noopener">{{ s.name }}</a>.</p>
    </template>
  </template>
  <Modal v-if="open && shown" :title="words(shown).name" wide @close="open = undefined">
    <label v-if="open.all.length > 1" class="wx-area-pick">Area <select v-model="chosen"><option v-for="a in open.all" :key="keyOf(a)" :value="keyOf(a)">{{ words(a).area }}{{ a.places?.length ? ' (yours)' : '' }}</option></select></label>
    <AlertText :alert="shown" :language="report?.language" />
  </Modal>
</template>
