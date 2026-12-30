<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type WasteArea } from '../api'
import { useWorkspace } from '../composables'
import { says } from '../waste'
import { hasRole } from '../workspace'
import PageHead from '../components/PageHead.vue'
import WastePanel from '../components/WastePanel.vue'
import WasteSetup from '../components/WasteSetup.vue'

// All areas with waste bins, and one of them.
const route = useRoute()
const router = useRouter()
const list = ref<WasteArea[]>()
let run = 0
const { current, error, ready, canEdit, reload } = useWorkspace(async (ws) => {
  const mine = ++run
  const got = await api.wasteAreas(ws)
  if (mine === run && JSON.stringify(got) !== JSON.stringify(list.value)) list.value = got
})
const timer = setInterval(() => !document.hidden && reload(), 30_000)
onUnmounted(() => clearInterval(timer))
const rows = computed(() => (list.value ?? []).map((a) => ({ a, says: says(a) })).sort((a, b) => (b.a.state?.full ?? -1) - (a.a.state?.full ?? -1) || (b.a.state?.due ?? -1) - (a.a.state?.due ?? -1) || a.a.name.localeCompare(b.a.name, undefined, { numeric: true })))
const id = computed(() => (typeof route.query.area === 'string' ? route.query.area : ''))
const one = computed(() => list.value?.find((a) => a.id === id.value))
const adding = ref(false)
const editing = ref(false)
const bump = ref(0)
function saved(area: string) {
  adding.value = editing.value = false
  bump.value++
  reload()
  if (area !== id.value) router.push({ query: { area } })
}
</script>

<template>
  <template v-if="id">
    <p class="winter-back"><RouterLink to="/waste">‹ All areas</RouterLink></p>
    <PageHead :title="one?.name ?? 'Area'">
      <template v-if="one && hasRole(one.workspaceId, 'editor')" #actions><button type="button" class="secondary" @click="editing = true">Settings</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <WastePanel :key="id" :area="id" :bump="bump" />
    <WasteSetup v-if="editing && one" :workspace="one.workspaceId" :area="one" @close="editing = false" @saved="saved" />
  </template>
  <template v-else>
    <PageHead title="Waste bins">
      <template v-if="canEdit && list?.length" #actions><button type="button" @click="adding = true">Add area</button></template>
    </PageHead>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="rows.length" class="hint">Which bins to empty next, in what order, and when the others will be full.</p>
    <div v-if="ready && !rows.length" class="stretch-empty">
      <h2>Empty the bins that need it</h2>
      <p>With a sensor in each bin the server learns how fast it fills and says when it will be full. Each morning you get a round of the bins that need it, in an order that makes a short way.</p>
      <p>Afterwards you see how full the bins were when somebody came: too early costs a trip, too late leaves waste on the ground.</p>
      <p v-if="canEdit"><button type="button" @click="adding = true">Add the first area</button></p>
      <p v-else class="hint">An editor of this workspace can add areas.</p>
    </div>
    <table v-else-if="rows.length" class="card">
      <thead><tr><th>Area</th><th>Now</th><th class="n">Bins</th><th class="n opt">On the next round</th><th class="n opt">Full on average</th></tr></thead>
      <tbody>
        <tr v-for="{ a, says: s } in rows" :key="a.id">
          <td><RouterLink :to="{ query: { area: a.id } }">{{ a.name }}</RouterLink></td>
          <td><i class="stretch-dot" :class="s.level" style="display: inline-block; margin-right: 8px"></i>{{ s.title }}<small v-if="s.text" class="sub">{{ s.text }}</small></td>
          <td class="n">{{ a.state?.bins }}</td><td class="n opt">{{ a.state?.soon }}</td><td class="n opt">{{ a.state ? `${Math.round(a.state.average)} %` : '' }}</td>
        </tr>
      </tbody>
    </table>
    <p v-else class="empty">Loading…</p>
    <WasteSetup v-if="adding" :workspace="current" @close="adding = false" @saved="saved" />
  </template>
</template>
