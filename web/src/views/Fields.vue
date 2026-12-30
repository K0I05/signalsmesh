<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type Crop, type Field } from '../api'
import { useWorkspace } from '../composables'
import { grows, LEVEL_COLOR, LEVEL_NAME, levelColor, says, unit } from '../farm'
import { hasRole } from '../workspace'
import HelpButton from '../components/HelpButton.vue'
import FieldMap from '../components/FieldMap.vue'
import FieldPanel from '../components/FieldPanel.vue'
import FieldSetup from '../components/FieldSetup.vue'
import PageHead from '../components/PageHead.vue'

// All fields with the frost to expect tonight, and one of them.
const route = useRoute()
const router = useRouter()
const list = ref<Field[]>()
const crops = ref<Crop[]>([])
let run = 0
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const got = await api.fields(ws)
  if (mine === run && JSON.stringify(got) !== JSON.stringify(list.value)) list.value = got
})
onMounted(async () => (crops.value = await api.crops().catch(() => [])))
const timer = setInterval(() => !document.hidden && reload(), 60_000)
onUnmounted(() => clearInterval(timer))

const rows = computed(() => (list.value ?? []).map((f) => ({ f, says: says(f), what: grows(f, crops.value) }))
  .sort((a, b) => b.f.level - a.f.level || (a.f.outlook?.low ?? 99) - (b.f.outlook?.low ?? 99) || a.f.name.localeCompare(b.f.name, undefined, { numeric: true })))
const id = computed(() => (typeof route.query.field === 'string' ? route.query.field : ''))
const one = computed(() => list.value?.find((f) => f.id === id.value))
const adding = ref(false)
const editing = ref(false)
const bump = ref(0)
const open = (field: string) => router.push({ query: { field } })
function saved(field: string) {
  adding.value = editing.value = false
  bump.value++
  reload()
  if (field !== id.value) open(field)
}
</script>

<template>
  <template v-if="id">
    <p class="winter-back"><RouterLink to="/fields">‹ All fields</RouterLink></p>
    <PageHead :title="one?.name ?? 'Field'">
      <template v-if="one?.hectares">{{ one.hectares.toFixed(1) }} ha</template>
      <template v-if="one && hasRole(one.workspaceId, 'editor')" #actions><button type="button" class="secondary" @click="editing = true">Settings</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <FieldPanel :key="id" :field="id" :crops="crops" :bump="bump" @changed="reload" />
    <FieldSetup v-if="editing && one" :workspace="one.workspaceId" :field="one" :crops="crops" :others="list?.filter((f) => f.id !== id)" @close="editing = false" @saved="saved" />
  </template>
  <div v-else class="landing">
    <header class="landing-bar">
      <h1>Fields <HelpButton /></h1>
      <span class="landing-filters"></span>
      <button v-if="canEdit && list?.length" type="button" class="secondary" @click="adding = true">Add field</button>
    </header>
    <p v-if="error" class="error landing-error" role="alert">{{ error }}</p>
    <div v-if="ready && !rows.length" class="stretch-empty">
      <h2>Know tonight's frost before it comes</h2>
      <p>Draw a field, say what grows on it and at which stage it is. The server works out every hour how cold the next 24 hours get at its lowest spot, compares that with what the crop stands, and warns in time. It also counts growing degree days.</p>
      <p>It works from the public weather forecast alone. A weather station at the field makes it better: the server learns night by night how the field differs from the forecast.</p>
      <p v-if="canEdit"><button type="button" @click="adding = true">Add the first field</button></p>
      <p v-else class="hint">An editor of this workspace can add fields.</p>
    </div>
    <div v-else-if="rows.length" class="landing-body">
      <div class="landing-main">
        <div class="landing-map"><FieldMap class="landing-map-box" :fields="list" @pick="open" @error="(m) => (error = m)" /></div>
        <div class="stretch-legend field-legend"><span v-for="(n, i) in LEVEL_NAME" :key="n"><i :style="{ background: LEVEL_COLOR[i] }"></i>{{ n }}</span></div>
      </div>
      <aside class="landing-side" aria-label="Fields by risk">
        <ul class="needs">
          <li v-for="{ f, says: s, what } in rows" :key="f.id">
            <button type="button" @click="open(f.id)">
              <i class="stretch-dot" :style="{ background: levelColor(f) }"></i>
              <span class="grow-name"><strong>{{ f.name }}</strong><small>{{ what.crop }}{{ what.stage ? `, ${what.stage.name.toLowerCase()}` : '' }}{{ f.degrees === undefined ? '' : ` · ${Math.round(f.degrees)} ${unit(f.setup?.method)}` }}</small><span><b>{{ s.title }}.</b> {{ s.text }}</span></span>
            </button>
          </li>
        </ul>
      </aside>
    </div>
    <p v-else class="empty pad">Loading…</p>
    <FieldSetup v-if="adding" :workspace="current" :crops="crops" :others="list" @close="adding = false" @saved="saved" />
  </div>
</template>
