<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Device, type Relation, type Relations, type RelationSuggestion, type Thing } from '../api'
import { useWorkspace } from '../composables'
import { confirm, say } from '../dialogs'
import { around, HIDDEN, holds, links, MOST, places, verb } from '../relations'
import { hasRole, nameOf, scope } from '../workspace'
import AffectsView from '../components/AffectsView.vue'
import AssetPanel from '../components/AssetPanel.vue'
import DevicePanel from '../components/DevicePanel.vue'
import PageHead from '../components/PageHead.vue'
import Pager from '../components/Pager.vue'
import RelationDiagram from '../components/RelationDiagram.vue'
import RelationDialog from '../components/RelationDialog.vue'
import RelationImport from '../components/RelationImport.vue'
import ThingPicker from '../components/ThingPicker.vue'

// How devices and assets hang together: what feeds what, what is where, and
// what trouble with one of them affects.
const route = useRoute()
const router = useRouter()
type View = 'diagram' | 'places' | 'list' | 'suggestions'
const view = ref<View>('diagram')
const ended = ref(false)
const got = ref<Relations>()
const suggested = ref<{ items: RelationSuggestion[]; total: number }>({ items: [], total: 0 })
const resources = ref<(Device & { of: 'device' | 'asset' })[]>([])
const bump = ref(0)
const { current, error, ready, canEdit, attempt, reload } = useWorkspace(async (ws) => {
  const [r, d, a, s] = await Promise.all([api.relations(ws, ended.value), api.listDevices(), api.assets(), canEdit.value ? api.relationSuggestions(ws) : { items: [], total: 0 }])
  got.value = r
  resources.value = [...d.map((x) => ({ ...x, of: 'device' as const })), ...a.map((x) => ({ ...x, of: 'asset' as const }))]
  suggested.value = s
  bump.value++
})
watch(ended, reload)
const timer = setInterval(() => !document.hidden && reload(), 30_000) // the alarms change
onUnmounted(() => clearInterval(timer))

const editable = computed<Thing[]>(() =>
  resources.value.filter((x) => hasRole(x.ownerWorkspace, 'editor')).map((x) => ({ id: x.id, name: x.name, kind: x.of, type: x.labels.kind, workspaceId: x.ownerWorkspace })))
const thingOf = (id: string | null) => (id ? got.value?.things[id] : undefined)
const nowOn = computed(() => (got.value?.items ?? []).filter((r) => holds(r)))

// ---- The diagram ----
const picked = computed(() => (typeof route.query.thing === 'string' ? route.query.thing : ''))
const pick = (id: string) => router.replace({ query: { ...route.query, thing: id && id !== picked.value ? id : undefined } })
const affects = ref<string[]>([])
watch(picked, () => (affects.value = []))
const all = computed(() => links(got.value?.items ?? []))
const boxes = computed(() => new Set(all.value.flatMap((l) => [l.from, l.to])))
const near = ref(false)
const tooMany = computed(() => boxes.value.size > MOST)
const shown = computed(() => (picked.value && (near.value || tooMany.value) ? around(all.value, picked.value) : all.value))
const shownBoxes = computed(() => new Set(shown.value.flatMap((l) => [l.from, l.to])).size)
const inDiagram = computed(() => Object.values(got.value?.things ?? {}).filter((t) => boxes.value.has(t.id)).sort((a, b) => a.name.localeCompare(b.name)))
const one = computed(() => thingOf(picked.value) ?? editable.value.find((t) => t.id === picked.value))
const mine = computed(() => nowOn.value.filter((r) => r.from === picked.value || r.to === picked.value))

// ---- Places ----
const tree = computed(() => places(got.value?.items ?? [], got.value?.things ?? {}))
const homeless = computed(() => {
  const inside = new Set(nowOn.value.filter((r) => r.kind === 'contains').map((r) => r.to))
  const has = new Set(nowOn.value.filter((r) => r.kind === 'contains').map((r) => r.from))
  return resources.value.filter((x) => scope.value.has(x.ownerWorkspace) && !inside.has(x.id) && !has.has(x.id)).length
})

// ---- The list ----
const search = ref('')
const SIZE = 50
const page = ref(0)
watch([search, view, current, ended], () => (page.value = 0))
const rows = computed(() => {
  const q = search.value.trim().toLowerCase()
  return (got.value?.items ?? [])
    .map((r) => ({ r, from: thingOf(r.from), to: thingOf(r.to) }))
    .filter((x) => !q || `${x.from?.name ?? ''} ${verb(x.r)} ${x.to?.name ?? ''} ${x.r.note ?? ''}`.toLowerCase().includes(q))
})
const adding = ref(false)
const changing = ref<Relation>()
const importing = ref(false)
const title = (r: Relation) => `${thingOf(r.from)?.name ?? 'Something hidden'} ${verb(r)} ${thingOf(r.to)?.name ?? 'something hidden'}`
async function end(r: Relation) {
  if (await confirm(`${title(r)}. End it now?`, { text: 'It no longer holds from now on. The past keeps it.', action: 'End it', danger: false }))
    await attempt(() => api.updateRelation(r.id, { endsAt: new Date().toISOString() }), 'Ended')
}
async function remove(r: Relation) {
  if (await confirm(`Delete that ${title(r)}?`, { text: 'As if it had never been. End it instead if it was true once.' })) await attempt(() => api.deleteRelation(r.id), 'Deleted')
}
async function save() {
  await attempt(async () => {
    const url = URL.createObjectURL(new Blob(['\ufeff', await api.relationsCsv(current.value)], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'relationships.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  })
}
const day = (s?: string) => (s ? new Date(s).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '')

// ---- Suggestions ----
const body = (s: RelationSuggestion) => ({ from: s.from.id, to: s.to.id, kind: s.kind })
const take = (s: RelationSuggestion) => attempt(() => api.addRelation({ ...body(s), medium: s.medium }), `${s.from.name} ${verb(s)} ${s.to.name}`)
const refuse = (s: RelationSuggestion) => attempt(() => api.refuseRelation(body(s)), 'It is not suggested again')
async function takeAll() {
  const list = suggested.value.items
  if (!(await confirm(`Add ${list.length} relationships?`, { text: 'All that are listed here. Look through them first: they are guesses from labels and names.', action: 'Add them', danger: false }))) return
  let failed = 0
  for (const s of list) await api.addRelation({ ...body(s), medium: s.medium }).catch(() => failed++)
  say(`${list.length - failed} added`)
  await reload()
  if (failed) error.value = `${failed} could not be added.`
}

const opened = ref<Device & { of: 'device' | 'asset' }>()
const show = (id: string) => (opened.value = resources.value.find((x) => x.id === id))
</script>

<template>
  <PageHead title="Relationships" scoped>
    What feeds, measures, controls and serves what, and what is where. Alarms use it to say what a failure affects and which alarm explains others.
    <template v-if="canEdit" #actions><button @click="adding = true">Add relationship</button></template>
  </PageHead>
  <p v-if="error && !adding && !changing && !importing" class="error" role="alert">{{ error }}</p>

  <div class="tabs" role="tablist">
    <button type="button" role="tab" :aria-selected="view === 'diagram'" @click="view = 'diagram'">Diagram</button>
    <button type="button" role="tab" :aria-selected="view === 'places'" @click="view = 'places'">Places</button>
    <button type="button" role="tab" :aria-selected="view === 'list'" @click="view = 'list'">List <small>{{ got?.items.length ?? '' }}</small></button>
    <button v-if="canEdit" type="button" role="tab" :aria-selected="view === 'suggestions'" @click="view = 'suggestions'">Suggestions <small>{{ suggested.total }}</small></button>
  </div>

  <p v-if="!ready || !got" class="empty">Loading…</p>

  <div v-else-if="!got.items.length && !ended && view !== 'suggestions'" class="stretch-empty">
    <h2>Say how things hang together</h2>
    <p>A pump feeds an ice pad, a sensor measures it, and the pad serves tonight's public skating. Once SignalsMesh knows that, the alarm of the pump names all three, and the alarm for warm ice stands below it instead of beside it.</p>
    <p v-if="canEdit">
      <button type="button" @click="adding = true">Add the first one</button>&nbsp;
      <button v-if="suggested.total" type="button" class="secondary" @click="view = 'suggestions'">Look at {{ suggested.total }} suggestions</button>
      <button v-else type="button" class="secondary" @click="importing = true">Import a table</button>
    </p>
    <p v-else class="hint">An editor of this workspace can add them.</p>
  </div>

  <template v-else-if="view === 'diagram'">
    <div class="toolbar">
      <label class="rel-find">Show <ThingPicker :model-value="picked" :things="inDiagram" label="Pick a device or asset" @update:model-value="(id) => id && id !== picked && pick(id)" /></label>
      <label v-if="picked && !tooMany" class="check"><input v-model="near" type="checkbox" /> Only what hangs together with it</label>
      <button v-if="picked" type="button" class="link" @click="pick('')">Show all</button>
    </div>
    <p v-if="!shown.length" class="hint">{{ picked && all.length ? 'Nothing feeds, measures, controls or serves it, or the other way round.' : 'Nothing feeds, measures, controls or serves anything yet. What is where is under Places.' }}</p>
    <p v-else-if="shownBoxes > MOST" class="card notice">{{ shownBoxes }} things are too many for one diagram. Pick one above to see what hangs together with it.</p>
    <template v-else>
      <RelationDiagram :links="shown" :things="got.things" :picked="picked" :affected="affects" @pick="pick" />
      <p class="hint rel-legend"><i class="feeds"></i> feeds, controls or serves: trouble goes along <i class="measures"></i> measures</p>
    </template>
    <section v-if="picked && one" class="card rel-side">
      <header>
        <h2>{{ one.name }}</h2>
        <span v-if="one.alarm" class="pill" :class="'sev-' + one.alarm">{{ one.alarm }} alarm</span>
        <button type="button" class="small secondary" @click="show(picked)">Open</button>
      </header>
      <div class="rel-side-cols">
        <div>
          <h3>If it stops</h3>
          <AffectsView :thing="picked" :name="one.name" :bump="bump" @loaded="affects = $event" @pick="pick" />
        </div>
        <div>
          <h3>Relationships</h3>
          <ul class="rel-lines">
            <li v-for="r in mine" :key="r.id">
              <span class="muted">{{ verb(r, r.to === picked) }}</span>&nbsp;
              <button v-if="thingOf(r.to === picked ? r.from : r.to)" type="button" class="link" @click="pick((r.to === picked ? r.from : r.to)!)">{{ thingOf(r.to === picked ? r.from : r.to)!.name }}</button>
              <span v-else class="muted">{{ HIDDEN.toLowerCase() }}</span>
            </li>
            <li v-if="!mine.length" class="muted">None.</li>
          </ul>
        </div>
      </div>
    </section>
  </template>

  <template v-else-if="view === 'places'">
    <table v-if="tree.length" class="card">
      <thead><tr><th>Place</th><th>What it is</th><th>Worst alarm in it</th></tr></thead>
      <tbody>
        <tr v-for="(n, i) in tree" :key="i" class="clickable" @click="show(n.thing.id)">
          <td :style="{ paddingLeft: `${14 + n.depth * 24}px` }"><button class="link name">{{ n.thing.name }}</button> <small v-if="n.inside" class="muted">{{ n.inside }} inside</small></td>
          <td>{{ (n.thing.type ?? n.thing.kind).replace(/-/g, ' ') }}</td>
          <td><span v-if="n.alarm" class="pill" :class="'sev-' + n.alarm">{{ n.alarm }}</span></td>
        </tr>
      </tbody>
    </table>
    <p v-else class="hint">Nothing is in a place yet. Add that a building contains a room, or a room a device.</p>
    <p v-if="homeless" class="hint">{{ homeless }} device{{ homeless === 1 ? ' or asset is' : 's and assets are' }} in no place.</p>
  </template>

  <template v-else-if="view === 'list'">
    <div class="toolbar">
      <input v-model="search" type="search" placeholder="Search by name, like pump or feeds" aria-label="Search relationships" />
      <label class="check"><input v-model="ended" type="checkbox" /> Also those that ended</label>
      <button type="button" class="secondary push" @click="save">Export</button>
      <button v-if="canEdit" type="button" class="secondary" @click="importing = true">Import</button>
    </div>
    <table class="card">
      <thead><tr><th>This</th><th>does what</th><th>to that</th><th class="opt">Since</th><th v-if="ended" class="opt">Until</th><th></th></tr></thead>
      <tbody>
        <tr v-for="{ r, from, to } in rows.slice(page * SIZE, (page + 1) * SIZE)" :key="r.id">
          <td><button v-if="from" class="link name" @click="show(from.id)">{{ from.name }}</button><span v-else class="muted">{{ HIDDEN }}</span></td>
          <td>{{ verb(r) }}<div v-if="r.note" class="hint">{{ r.note }}</div></td>
          <td><button v-if="to" class="link name" @click="show(to.id)">{{ to.name }}</button><span v-else class="muted">{{ HIDDEN }}</span></td>
          <td class="opt nowrap">{{ day(r.startsAt) }}<span v-if="Date.parse(r.startsAt) > Date.now()" class="pill">planned</span></td>
          <td v-if="ended" class="opt nowrap">{{ day(r.endsAt) }}</td>
          <td class="actions">
            <template v-if="r.canEdit">
              <button class="small secondary" @click="changing = r">Change</button>
              <button v-if="holds(r) && !r.endsAt" class="small secondary" @click="end(r)">End</button>
              <button class="danger small" @click="remove(r)">Delete</button>
            </template>
          </td>
        </tr>
        <tr v-if="!rows.length"><td :colspan="ended ? 6 : 5" class="empty">Nothing matches.</td></tr>
      </tbody>
    </table>
    <Pager v-model="page" :total="rows.length" :size="SIZE" />
    <p v-if="got.cut" class="hint">There are more, which are not listed.</p>
  </template>

  <template v-else>
    <p class="hint">Guesses from labels such as <code>room=plant-room</code> or <code>feeds=ice-pad</code>, from names that begin with the name of something else, and from the stations of fields. Nothing is added until you say so.</p>
    <div v-if="suggested.items.length > 1" class="toolbar"><button type="button" class="secondary push" @click="takeAll">Add all {{ suggested.items.length }}</button></div>
    <table class="card">
      <thead><tr><th>This</th><th>does what</th><th>to that</th><th class="opt">Why</th><th></th></tr></thead>
      <tbody>
        <tr v-for="s in suggested.items" :key="s.from.id + s.kind + s.to.id">
          <td><b>{{ s.from.name }}</b></td>
          <td>{{ verb(s) }}</td>
          <td><b>{{ s.to.name }}</b></td>
          <td class="opt hint">{{ s.why }}<template v-if="s.from.workspaceId !== current"> ({{ nameOf(s.from.workspaceId) }})</template></td>
          <td class="actions"><button class="small" @click="take(s)">Add</button><button class="small secondary" @click="refuse(s)">No</button></td>
        </tr>
        <tr v-if="!suggested.items.length"><td colspan="5" class="empty">There is nothing to suggest.</td></tr>
      </tbody>
    </table>
    <p v-if="suggested.total > suggested.items.length" class="hint">The first {{ suggested.items.length }} of {{ suggested.total }}. More follow when these are dealt with.</p>
  </template>

  <RelationDialog v-if="adding" :things="editable" :one="view === 'diagram' ? picked : ''" @close="adding = false" @saved="reload" />
  <RelationDialog v-if="changing" :things="editable" :relation="changing" @close="changing = undefined" @saved="reload" />
  <RelationImport v-if="importing" :workspace="current" @close="importing = false" @saved="reload" />
  <DevicePanel v-if="opened?.of === 'device'" :key="opened.id" :device="opened" start="relations" @close="opened = undefined" @changed="reload" />
  <AssetPanel v-else-if="opened" :key="opened.id" :asset="opened" start="relations" @close="opened = undefined" @changed="reload" />
</template>
