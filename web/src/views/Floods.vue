<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Flood } from '../api'
import { useWorkspace } from '../composables'
import { FLOOD_COLOR, FLOOD_NAME, floodColor, says } from '../flood'
import { hasRole } from '../workspace'
import FloodMap from '../components/FloodMap.vue'
import FloodPanel from '../components/FloodPanel.vue'
import FloodSetup from '../components/FloodSetup.vue'
import HelpButton from '../components/HelpButton.vue'
import PageHead from '../components/PageHead.vue'

// All places where water may reach a road, and one of them.
const route = useRoute()
const router = useRouter()
const list = ref<Flood[]>()
let run = 0
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const got = await api.floods(ws)
  if (mine === run && JSON.stringify(got) !== JSON.stringify(list.value)) list.value = got
})
const timer = setInterval(() => !document.hidden && reload(), 20_000)
onUnmounted(() => clearInterval(timer))

const rows = computed(() => (list.value ?? []).map((f) => ({ f, says: says(f) }))
  .sort((a, b) => (b.f.state?.level ?? -1) - (a.f.state?.level ?? -1) || (a.f.state?.below ?? 99) - (b.f.state?.below ?? 99) || a.f.name.localeCompare(b.f.name, undefined, { numeric: true })))
const nowhere = computed(() => rows.value.filter(({ f }) => !f.position).length)
const id = computed(() => (typeof route.query.place === 'string' ? route.query.place : ''))
const one = computed(() => list.value?.find((f) => f.id === id.value))
const adding = ref(false)
const editing = ref(false)
const bump = ref(0)
const open = (place: string) => router.push({ query: { place } })
function saved(place: string) {
  adding.value = editing.value = false
  bump.value++
  reload()
  if (place !== id.value) open(place)
}
</script>

<template>
  <template v-if="id">
    <p class="winter-back"><RouterLink to="/floods">‹ All places</RouterLink></p>
    <PageHead :title="one?.name ?? 'Place'">
      <template v-if="one && hasRole(one.workspaceId, 'editor')" #actions><button type="button" class="secondary" @click="editing = true">Settings</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <FloodPanel :key="id" :place="id" :bump="bump" />
    <FloodSetup v-if="editing && one" :workspace="one.workspaceId" :place="one" :others="list?.filter((f) => f.id !== id)" @close="editing = false" @saved="saved" />
  </template>
  <div v-else class="landing">
    <header class="landing-bar">
      <h1>Floods <HelpButton /></h1>
      <span class="landing-filters"></span>
      <button v-if="canEdit && list?.length" type="button" class="secondary" @click="adding = true">Add place</button>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div v-if="ready && !rows.length" class="stretch-empty">
      <h2>Know before the water is on the road</h2>
      <p>Choose a sensor at a stream, a culvert or an underpass and say how high the road is. The server works out how fast the water rises and when it gets there, raises an alarm in time, and keeps a list of every high water.</p>
      <p>The starter pack Flood warning also proposes messages for signs.</p>
      <p v-if="canEdit"><button type="button" @click="adding = true">Add the first place</button></p>
      <p v-else class="hint">An editor of this workspace can add places.</p>
    </div>
    <div v-else-if="rows.length" class="landing-body">
      <div class="landing-main">
        <div class="landing-map"><FloodMap class="landing-map-box" :places="list" @pick="open" @error="(m) => (error = m)" /></div>
        <div class="stretch-legend field-legend"><span v-for="(n, i) in FLOOD_NAME" :key="n"><i :style="{ background: FLOOD_COLOR[i] }"></i>{{ n }}</span></div>
      </div>
      <aside class="landing-side" aria-label="Places by risk">
        <ul class="needs">
          <li v-for="{ f, says: s } in rows" :key="f.id">
            <button type="button" @click="open(f.id)">
              <i class="stretch-dot" :style="{ background: floodColor(f) }"></i>
              <span class="grow-name"><strong>{{ f.name }}</strong><small v-if="f.rain">{{ f.rain.h1.toFixed(1) }} mm of rain in the last hour</small><span><b>{{ s.title }}.</b> {{ s.text }}</span></span>
            </button>
          </li>
        </ul>
        <p v-if="nowhere" class="hint pad">{{ nowhere }} {{ nowhere === 1 ? 'place is' : 'places are' }} not on the map. Set where under Settings.</p>
      </aside>
    </div>
    <p v-else class="empty pad">Loading…</p>
    <FloodSetup v-if="adding" :workspace="current" :others="list" @close="adding = false" @saved="saved" />
  </div>
</template>
