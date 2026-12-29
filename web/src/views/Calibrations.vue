<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api, type Calibration } from '../api'
import { CAL_RESULT, CAL_STATE, day } from '../calibration'
import { useWorkspace } from '../composables'
import { say } from '../dialogs'
import { hasChildren, nameOf } from '../workspace'
import PageHead from '../components/PageHead.vue'

const route = useRoute()
const list = ref<Calibration[]>([])
const { current, error, ready } = useWorkspace(async (ws) => {
  list.value = await api.workspaceCalibrations(ws)
})
const state = ref(String(route.query.state ?? '') === 'due' ? 'due' : '')
const search = ref('')
const DUE = ['failed', 'overdue']
const count = (s: string) => list.value.filter((c) => c.state === s).length
const shown = computed(() => {
  const words = search.value.toLowerCase().split(/\s+/).filter(Boolean)
  return list.value.filter(
    (c) =>
      (!state.value || (state.value === 'due' ? DUE.includes(c.state!) : c.state === state.value)) &&
      words.every((w) => `${c.deviceName} ${c.stream} ${c.doneBy ?? ''} ${c.certificate ?? ''}`.toLowerCase().includes(w)),
  )
})
async function save() {
  try {
    const text = await api.calibrationsCsv(current.value)
    const url = URL.createObjectURL(new Blob(['\ufeff', text], { type: 'text/csv;charset=utf-8' }))
    Object.assign(document.createElement('a'), { href: url, download: 'calibrations.csv' }).click()
    setTimeout(() => URL.revokeObjectURL(url), 10000)
  } catch (e) {
    say((e as Error).message)
  }
}
</script>

<template>
  <PageHead title="Calibrations" scoped>
    When each instrument was last calibrated, and when it is due again.
    <template #actions><button class="secondary" :disabled="!list.length" @click="save">Download</button></template>
  </PageHead>
  <p v-if="error" class="error">{{ error }}</p>
  <div class="toolbar">
    <input v-model="search" type="search" placeholder="Search by device, stream, person or certificate" aria-label="Search calibrations" />
    <select v-model="state" aria-label="State">
      <option value="">All {{ list.length }}</option>
      <option value="due">Failed or overdue ({{ count('failed') + count('overdue') }})</option>
      <option value="soon">Due within 30 days ({{ count('soon') }})</option>
      <option value="ok">In date ({{ count('ok') }})</option>
      <option value="none">No date set ({{ count('none') }})</option>
    </select>
  </div>
  <table class="card">
    <thead><tr><th>Device</th><th>Stream</th><th>State</th><th>Next</th><th>Last</th><th class="opt">Result</th><th class="opt">Certificate</th><th v-if="hasChildren" class="opt">Workspace</th></tr></thead>
    <tbody>
      <tr v-for="c in shown" :key="c.id">
        <td><RouterLink class="name" :to="{ path: '/devices', query: { device: c.deviceId, tab: 'calibration' } }">{{ c.deviceName }}</RouterLink></td>
        <td><code>{{ c.stream }}</code></td>
        <td><span class="pill mark" :class="`mark-${CAL_STATE[c.state!].mark}`">{{ CAL_STATE[c.state!].name }}</span></td>
        <td class="nowrap">{{ day(c.dueOn) || '–' }}</td>
        <td class="nowrap">{{ day(c.doneOn) }}</td>
        <td class="opt">{{ CAL_RESULT[c.result] }}</td>
        <td class="opt">{{ c.certificate }}</td>
        <td v-if="hasChildren" class="opt">{{ nameOf(c.workspaceId) }}</td>
      </tr>
      <tr v-if="!shown.length">
        <td :colspan="hasChildren ? 8 : 7" class="empty">
          {{ !ready ? 'Loading…' : list.length ? 'None fits the filter.' : 'Nothing recorded yet. Open a device and write its first calibration under the Calibration tab.' }}
        </td>
      </tr>
    </tbody>
  </table>
</template>

<style scoped>
.mark { margin-left: 0; }
</style>
