<script setup lang="ts">
import { api, formatLabels, type CalcSpec, type Processor } from '../api'
import { when } from '../composables'
import { blankCalculation, useProcessors } from '../processing'
import CalculationFields from '../components/CalculationFields.vue'
import TrialPanel from '../components/TrialPanel.vue'
import InsideHint from '../components/InsideHint.vue'
import PageHead from '../components/PageHead.vue'
import { ask, daysAgo, say } from '../dialogs'

const {
  workspaces, current, error, ready, canEdit, attempt, list, devices, waiting, name, spec, editing, asJson, json, open,
  reset, edit, toggleJson, save, toggle, remove, test, deviceName,
} = useProcessors<CalcSpec>('calculation', api.calculations, blankCalculation)

async function backfill(p: Processor<CalcSpec>) {
  const d = await ask(`Backfill ${p.name}`, { text: 'Works out results for data that is already stored.', label: 'From', type: 'date', value: daysAgo(7), action: 'Backfill' })
  if (!d) return
  await attempt(async () => {
    const { queued } = await api.calculations.backfill(p.id, new Date(d).toISOString())
    say(`${queued} samples are being worked through.`)
  })
}
function describe(s: CalcSpec) {
  if (s.kind === 'geofence') return `zones: ${s.zones?.map((z) => z.name).join(', ')}`
  if (s.kind === 'levels') {
    const l = s.levels!
    return `${l.stream} from ${l.value}: ${l.steps.map((x) => `${x.name} ${l.below ? '≤' : '≥'} ${x.at}`).join(', ')}`
  }
  if (s.kind === 'quality') {
    const [n, m] = [Object.keys(s.quality?.streams ?? {}).length, s.quality?.agree?.length ?? 0]
    return `limits for ${n} stream${n === 1 ? '' : 's'}` + (m ? `, ${m} rule${m === 1 ? '' : 's'} between readings` : '') + (s.quality?.near ? ', neighbours compared' : '')
  }
  return (s.outputs ?? []).map((o) => `${o.stream ?? o.attribute} = ${o.fn ? `${o.fn} of ` : ''}${o.expr || '1'}`).join('; ')
}
const from = (s: CalcSpec) =>
  s.source.resourceId ? (deviceName.value.get(s.source.resourceId) ?? 'one resource') : formatLabels(s.source.labels)
const to = (s: CalcSpec) => (!s.to ? 'itself' : s.to.resourceId ? 'one resource' : `${s.to.kind}s with the same ${s.to.label}`)
</script>

<template>
  <PageHead title="Calculations" scoped>
    A calculation works out new values as data comes in: a formula over a device's streams and attributes, one figure for
    many devices, whether something is inside an area, how severe a reading is, or whether it can be trusted. For averages over time, use a <RouterLink to="/flows">flow</RouterLink>.
    <template #actions>
      <button v-if="canEdit && !open" @click="open = true">New calculation</button>
    </template>
  </PageHead>
  <p v-if="waiting" class="hint">{{ waiting }} changes are waiting to be worked through.</p>
  <p v-if="error" class="error">{{ error }}</p>

  <form v-if="canEdit && open" class="card form" @submit.prevent="save">
    <label>Name <input v-model="name" required placeholder="Dew point" /></label>
    <template v-if="!asJson">
      <CalculationFields v-model="spec" :devices="devices" />
    </template>
    <label v-else class="full">Definition <textarea v-model="json" rows="18" spellcheck="false" required /></label>

    <TrialPanel :devices="devices" :run="test" :condition="!!spec.when && spec.kind === 'expression'" :past="spec.kind === 'quality'" />
    <div class="full actions">
      <button type="submit">{{ editing ? 'Save changes' : 'Create calculation' }}</button>
      <button type="button" class="secondary" @click="toggleJson">{{ asJson ? 'Back to the form' : 'Edit as JSON' }}</button>
      <button type="button" class="secondary" @click="reset">Cancel</button>
    </div>
  </form>

  <table class="card">
    <thead><tr><th>Calculation</th><th>Runs on</th><th>Writes to</th><th>Last run</th><th></th></tr></thead>
    <tbody>
      <tr v-for="p in list" :key="p.id">
        <td>{{ p.name }} <span v-if="!p.enabled" class="pill">paused</span><div class="hint">{{ describe(p.spec) }}</div></td>
        <td>{{ from(p.spec) }}</td>
        <td>{{ p.spec.kind === 'quality' ? 'a mark on each reading' : to(p.spec) }}</td>
        <td>
          {{ p.spec.kind === 'quality' ? 'with each reading' : when(p.lastRunAt) || 'not yet' }}
          <div v-if="p.runs" class="hint">{{ p.runs.toLocaleString() }} run{{ p.runs === 1 ? '' : 's' }}</div>
          <div v-if="p.lastError" class="error">{{ p.lastError }}</div>
        </td>
        <td v-if="canEdit" class="actions">
          <button class="small" @click="edit(p)">Edit</button>
          <button v-if="p.spec.kind !== 'rollup' && p.spec.kind !== 'levels' && p.spec.kind !== 'quality' && p.enabled" class="small" @click="backfill(p)">Backfill</button>
          <button class="small" @click="toggle(p)">{{ p.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(p)">Delete</button>
        </td>
      </tr>
      <tr v-if="!list.length"><td colspan="5" class="empty">No calculations yet.</td></tr>
    </tbody>
  </table>
  <InsideHint v-if="ready && !list.length" />
</template>
