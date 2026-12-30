<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Parking } from '../api'
import { useWorkspace } from '../composables'
import { PARK_COLOR, PARK_NAME, parkColor, says } from '../parking'
import { hasRole } from '../workspace'
import HelpButton from '../components/HelpButton.vue'
import PageHead from '../components/PageHead.vue'
import ParkingMap from '../components/ParkingMap.vue'
import ParkingPanel from '../components/ParkingPanel.vue'
import ParkingSetup from '../components/ParkingSetup.vue'

// All streets and lots to park, and one of them.
const route = useRoute()
const router = useRouter()
const list = ref<Parking[]>()
let run = 0
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const got = await api.parkings(ws)
  if (mine === run && JSON.stringify(got) !== JSON.stringify(list.value)) list.value = got
})
const timer = setInterval(() => !document.hidden && reload(), 20_000)
onUnmounted(() => clearInterval(timer))

const rows = computed(() => (list.value ?? []).map((p) => ({ p, says: says(p) }))
  .sort((a, b) => (b.p.state?.used ?? -1) - (a.p.state?.used ?? -1) || a.p.name.localeCompare(b.p.name, undefined, { numeric: true })))
const sum = computed(() => {
  const on = rows.value.flatMap(({ p }) => (p.setup?.enabled && p.state ? [p.state] : []))
  return on.length > 1 ? `${on.reduce((n, s) => n + s.free, 0).toLocaleString()} of ${on.reduce((n, s) => n + s.known, 0).toLocaleString()} spaces are free` : ''
})
const nowhere = computed(() => rows.value.filter(({ p }) => !p.position).length)
const id = computed(() => (typeof route.query.place === 'string' ? route.query.place : ''))
const one = computed(() => list.value?.find((p) => p.id === id.value))
const others = computed(() => list.value?.filter((p) => p.id !== id.value) ?? [])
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
    <p class="winter-back"><RouterLink to="/parking">‹ All places to park</RouterLink></p>
    <PageHead :title="one?.name ?? 'Place to park'">
      <template v-if="one && hasRole(one.workspaceId, 'editor')" #actions><button type="button" class="secondary" @click="editing = true">Settings</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <ParkingPanel :key="id" :place="id" :others="others" :bump="bump" />
    <ParkingSetup v-if="editing && one" :workspace="one.workspaceId" :place="one" :others="others" @close="editing = false" @saved="saved" />
  </template>
  <div v-else class="landing">
    <header class="landing-bar">
      <h1>Parking <HelpButton /></h1>
      <span class="landing-filters">{{ sum }}</span>
      <button v-if="canEdit && list?.length" type="button" class="secondary" @click="adding = true">Add place</button>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div v-if="ready && !rows.length" class="stretch-empty">
      <h2>See where there is room to park</h2>
      <p>Count cars with a sensor in each space or with counters at the ways in and out. The server says how many spaces are free now, how full each street or lot usually is at each hour, and which cars stay longer than they may.</p>
      <p>The starter pack Parking also proposes messages for signs.</p>
      <p v-if="canEdit"><button type="button" @click="adding = true">Add the first place</button></p>
      <p v-else class="hint">An editor of this workspace can add places.</p>
    </div>
    <div v-else-if="rows.length" class="landing-body">
      <div class="landing-main">
        <div class="landing-map"><ParkingMap class="landing-map-box" :places="list" @pick="open" @error="(m) => (error = m)" /></div>
        <div class="stretch-legend field-legend"><span>Free spaces now:</span><span v-for="(n, i) in PARK_NAME" :key="n"><i :style="{ background: PARK_COLOR[i] }"></i>{{ i ? n : 'Room' }}</span></div>
      </div>
      <aside class="landing-side" aria-label="Places, the fullest first">
        <ul class="needs">
          <li v-for="{ p, says: s } in rows" :key="p.id">
            <button type="button" @click="open(p.id)">
              <i class="stretch-dot" :style="{ background: parkColor(p) }"></i>
              <span class="grow-name"><strong>{{ p.name }}</strong><small v-if="p.state && p.setup?.enabled">{{ Math.round(p.state.used) }} % taken</small><span><b>{{ s.title }}.</b> {{ s.text }}</span></span>
            </button>
          </li>
        </ul>
        <p v-if="nowhere" class="hint pad">{{ nowhere }} {{ nowhere === 1 ? 'place is' : 'places are' }} not on the map. Set where under Settings.</p>
      </aside>
    </div>
    <p v-else class="empty pad">Loading…</p>
    <ParkingSetup v-if="adding" :workspace="current" :others="list" @close="adding = false" @saved="saved" />
  </div>
</template>
