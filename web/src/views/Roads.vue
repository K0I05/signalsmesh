<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type StretchMap as Report } from '../api'
import { useWorkspace } from '../composables'
import { CONDITION, dayTime, mapColor, roadSays } from '../road'
import { hasRole, scope } from '../workspace'
import HelpButton from '../components/HelpButton.vue'
import RoadImport from '../components/RoadImport.vue'
import StretchMap from '../components/StretchMap.vue'
import StretchPanel from '../components/StretchPanel.vue'

// What to expect on all roads in the next 24 hours.
const route = useRoute()
const router = useRouter()
const data = ref<Report>()
const bump = ref(0)
let run = 0
const { current, error, ready, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const got = await api.stretches(ws)
  if (mine === run && JSON.stringify(got) !== JSON.stringify(data.value)) data.value = got
})
const timer = setInterval(() => !document.hidden && reload(), 60_000)
onUnmounted(() => clearInterval(timer))

const HOUR = 3600_000
// The newest forecast sets the hours of the slider.
const first = computed(() => Math.max(0, ...(data.value?.roads ?? []).map((r) => (r.at ? Date.parse(r.at) : 0))))
const ahead = ref(0)
const time = computed(() => first.value + ahead.value * HOUR)
const words = computed(() => (ahead.value === 0 ? 'now' : `in ${ahead.value} h`))
const playing = ref(false)
let beat = 0
watch(playing, (p) => {
  clearInterval(beat)
  if (p) beat = window.setInterval(() => (ahead.value = (ahead.value + 1) % 25), 600)
})
onUnmounted(() => clearInterval(beat))

const LEVEL = { bad: 0, warn: 1, good: 2 }
const rows = computed(() => (data.value?.roads ?? []).map((r) => ({ r, says: r.stretches.length ? roadSays(r, data.value!.conditions) : undefined }))
  .sort((a, b) => (a.says ? LEVEL[a.says.level] : 3) - (b.says ? LEVEL[b.says.level] : 3) || (a.says?.first ?? 0) - (b.says?.first ?? 0) || a.r.name.localeCompare(b.r.name, undefined, { numeric: true })))
const used = computed(() => (data.value?.conditions ?? []).filter((_, i) => data.value!.roads.some((r) => r.stretches.some((s) => s.codes.includes(String(i))))))
const unsure = computed(() => data.value?.roads.some((r) => r.stretches.some((s) => s.unsure)))

const mapEl = ref<InstanceType<typeof StretchMap>>()
const roadId = computed(() => (typeof route.query.road === 'string' ? route.query.road : ''))
const road = computed(() => data.value?.roads.find((r) => r.id === roadId.value))
const picked = ref<number | null>(null)
function open(id: string, stretch: number | null = null) {
  picked.value = stretch
  if (id !== roadId.value) router.push({ query: { road: id } })
  if (stretch === null) mapEl.value?.go(id)
}
const mayAdd = computed(() => [...scope.value].some((id) => hasRole(id, 'editor')))
const adding = ref(false)
</script>

<template>
  <div class="landing">
    <header class="landing-bar">
      <h1>Road forecast <HelpButton /></h1>
      <div v-if="first" class="landing-filters stretch-time">
        <button type="button" class="secondary small" :aria-label="playing ? 'Pause' : 'Play the next 24 hours'" @click="playing = !playing">{{ playing ? '❚❚' : '▶' }}</button>
        <input v-model.number="ahead" type="range" min="0" max="24" aria-label="Hour of the forecast" :aria-valuetext="`${dayTime(time)}, ${words}`" @input="playing = false" />
        <span><b>{{ dayTime(time) }}</b> {{ words }}</span>
      </div>
      <button v-if="mayAdd && data?.roads.length" type="button" class="secondary" @click="adding = true">Add roads</button>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div v-if="ready && data && !data.roads.length" class="stretch-empty">
      <h2>Know where the road freezes first</h2>
      <p>The server can forecast roads stretch by stretch: how cold each kilometre gets in the next 24 hours and what lies on it. It goes by the weather stations around, the public weather forecast, and by bridges, hills and shade.</p>
      <p v-if="mayAdd"><button type="button" @click="adding = true">Add roads from a file</button></p>
      <p v-if="mayAdd" class="hint">Or draw one: make an asset under <RouterLink to="/assets">Assets</RouterLink>, draw its line in the tab Position and switch the forecast on in the tab Road forecast.</p>
      <p v-else class="hint">An editor of this workspace can add roads.</p>
    </div>
    <div v-else-if="data" class="landing-body">
      <div class="landing-main">
        <StretchMap ref="mapEl" :data="data" :time="time" :road="roadId" :picked="picked" @pick="open" @error="(m) => (error = m)" />
        <div class="stretch-legend">
          <span v-for="c in used" :key="c"><i :style="{ background: mapColor(c) }"></i>{{ CONDITION[c] }}</span>
          <span v-if="unsure" title="No weather station within 30 km"><i class="dashed"></i>less certain</span>
        </div>
      </div>
      <aside class="landing-side" aria-label="Beside the map">
        <template v-if="road">
          <div class="landing-side-head"><button type="button" class="link" @click="router.push({ query: {} })">‹ All roads</button></div>
          <h2>{{ road.name }}</h2>
          <div class="stretch-side"><StretchPanel v-model:hour="ahead" v-model:picked="picked" :resource="road.id" :can-edit="hasRole(road.workspaceId, 'editor')" :bump="bump" @changed="reload" /></div>
        </template>
        <ul v-else class="needs">
          <li v-for="{ r, says } in rows" :key="r.id">
            <button type="button" @click="open(r.id)">
              <i class="stretch-dot" :class="says?.level"></i>
              <span class="grow-name"><strong>{{ r.name }}</strong><span>{{ says?.text ?? (r.problem ? `No forecast: ${r.problem}` : 'The first forecast is on its way') }}</span></span>
            </button>
          </li>
        </ul>
      </aside>
    </div>
    <p v-else class="empty pad">{{ ready ? '' : 'Loading…' }}</p>
    <RoadImport v-if="adding" :workspace="current" @close="adding = false" @added="((adding = false), bump++, reload())" />
  </div>
</template>
