<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type WorkZone } from '../api'
import { useWorkspace } from '../composables'
import { EFFECTS, STATE, between, road, span, wordFor } from '../work'
import { hasChildren, nameOf } from '../workspace'
import InsideHint from '../components/InsideHint.vue'
import LaneStrip from '../components/LaneStrip.vue'
import PageHead from '../components/PageHead.vue'
import WorkFeeds from '../components/WorkFeeds.vue'
import WorkZoneForm from '../components/WorkZoneForm.vue'
import WorkZonePanel from '../components/WorkZonePanel.vue'

const VIEWS = { now: 'Now and planned', over: 'Over', feeds: 'Feeds' }
type View = keyof typeof VIEWS
const route = useRoute()
const router = useRouter()
const view = computed<View>({
  get: () => (String(route.query.view) in VIEWS ? (route.query.view as View) : 'now'),
  set: (v) => router.replace({ query: v === 'now' ? {} : { view: v } }),
})
const list = ref<WorkZone[]>([])
const loaded = ref(false)
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const v = view.value
  if (v === 'feeds') return
  const got = await api.workZones(ws, v === 'over')
  if (v !== view.value || ws !== current.value) return
  list.value = got
  loaded.value = true
})
watch(view, () => ((list.value = []), (loaded.value = false), reload()))
const timer = setInterval(() => !document.hidden && reload(), 30000)
onUnmounted(() => clearInterval(timer))

const search = ref('')
const RANK = { overdue: 0, active: 1, planned: 2, ended: 3, cancelled: 3 }
const found = computed(() => {
  const q = search.value.trim().toLowerCase()
  const hits = list.value.filter((z) => !q || `${z.name} ${road(z.spec)} ${between(z.spec)} ${z.sharedBy ?? ''}`.toLowerCase().includes(q))
  return view.value === 'now' ? hits.sort((a, b) => RANK[a.state] - RANK[b.state] || a.spec.starts.localeCompare(b.spec.starts)) : hits
})

const picked = computed(() => (typeof route.query.zone === 'string' ? route.query.zone : ''))
const open = (id: string) => router.push({ query: { ...route.query, zone: id } })
function shut() {
  const { zone: _, ...query } = route.query
  router.replace({ query })
}
const editing = ref<WorkZone | null>(null)
const making = ref(false)
function saved(z: WorkZone) {
  making.value = false
  editing.value = null
  reload()
  open(z.id)
}
function edit(z: WorkZone) {
  shut()
  editing.value = z
}
</script>

<template>
  <PageHead title="Work zones" scoped>
    Where people work on the road: when, which lanes, and with which signs and cameras. They are on the Overview map, can be shared like
    devices, and can go out as a feed.
    <template v-if="canEdit && view !== 'feeds'" #actions><button @click="making = true">New work zone</button></template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="tabs" role="tablist">
    <button v-for="(title, v) in VIEWS" :key="v" type="button" role="tab" :aria-selected="view === v" @click="view = v">{{ title }}</button>
  </div>
  <WorkFeeds v-if="view === 'feeds'" />
  <template v-else>
    <div v-if="list.length > 5" class="toolbar"><input v-model="search" type="search" placeholder="Search by name, road or place" aria-label="Search work zones" /></div>
    <table class="card">
      <thead><tr><th>Work zone</th><th>State</th><th class="opt">Traffic</th><th>Planned</th></tr></thead>
      <tbody>
        <tr v-for="z in found" :key="z.id">
          <td>
            <a class="name" :href="`/work-zones?zone=${z.id}`" @click.prevent="open(z.id)">{{ z.name }}</a>
            <div class="hint">{{ [road(z.spec), between(z.spec), hasChildren && !z.sharedBy ? nameOf(z.ownerWorkspace) : ''].filter(Boolean).join(' · ') }}<span v-if="z.sharedBy" class="pill shared">shared by {{ z.sharedBy }}</span></div>
          </td>
          <td><span class="pill" :class="STATE[z.state].pill">{{ STATE[z.state].name }}</span><div v-if="z.spec.workers" class="hint">workers there</div></td>
          <td class="opt"><LaneStrip v-if="z.spec.lanes?.length" :lanes="z.spec.lanes" /><div class="hint">{{ wordFor(EFFECTS, z.effect) }}</div></td>
          <td>{{ span(z.spec.starts, z.spec.ends) }}</td>
        </tr>
        <tr v-if="!found.length">
          <td colspan="4" class="empty">{{ !loaded ? 'Loading…' : list.length ? 'No work zone matches.' : view === 'now' ? 'No work is going on or planned.' : 'No work zone is over yet.' }}</td>
        </tr>
      </tbody>
    </table>
    <InsideHint v-if="ready && !list.length" />
  </template>
  <WorkZonePanel v-if="picked" :id="picked" :key="picked" @close="shut" @changed="reload" @edit="edit" />
  <WorkZoneForm v-if="making || editing" :zone="editing ?? undefined" @close="((making = false), (editing = null))" @saved="saved" />
</template>
