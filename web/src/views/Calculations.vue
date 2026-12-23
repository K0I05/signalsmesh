<script setup lang="ts">
import { api, formatLabels, type CalcSpec, type Processor } from '../api'
import { when } from '../composables'
import { useProcessors } from '../processing'
import InputsEditor from '../components/InputsEditor.vue'
import JsonInput from '../components/JsonInput.vue'
import SourcePicker from '../components/SourcePicker.vue'
import TargetPicker from '../components/TargetPicker.vue'
import TrialPanel from '../components/TrialPanel.vue'

const blank = (): CalcSpec => ({ kind: 'expression', source: { kind: 'device' }, outputs: [{ stream: '', expr: '' }] })
const {
  workspaces, current, error, canEdit, attempt, list, devices, waiting, name, spec, editing, asJson, json, open,
  reset, edit, toggleJson, save, toggle, remove, test, deviceName,
} = useProcessors<CalcSpec>('calculation', api.calculations, blank)

const FNS = ['avg', 'min', 'max', 'sum', 'count', 'distinct', 'median', 'stddev']
function setKind(kind: CalcSpec['kind']) {
  const s = spec.value
  if (kind === 'geofence')
    spec.value = { kind, source: s.source, position: { lat: 'latitude', lon: 'longitude' }, zones: [{ name: '', shapes: [] }] }
  else
    spec.value = {
      kind,
      source: s.source,
      inputs: s.inputs,
      when: s.when,
      outputs: (s.outputs ?? blank().outputs!).map((o) => ({ ...o, fn: kind === 'rollup' ? (o.fn ?? 'avg') : undefined })),
      to: kind === 'rollup' ? (s.to ?? { label: '', kind: 'asset' }) : s.to,
    }
}
function setOutput(i: number, e: Event) {
  const o = spec.value.outputs![i]
  const attr = (e.target as HTMLSelectElement).value === 'attribute'
  const n = o.stream ?? o.attribute ?? ''
  spec.value.outputs![i] = { ...o, stream: attr ? undefined : n, attribute: attr ? n : undefined, scope: undefined }
}
function setZoneFrom(i: number, e: Event) {
  const attr = (e.target as HTMLSelectElement).value === 'attribute'
  const z = spec.value.zones![i]
  spec.value.zones![i] = attr ? { name: z.name, attribute: '' } : { name: z.name, shapes: [] }
}
async function backfill(p: Processor<CalcSpec>) {
  const d = window.prompt('Work out results for stored data from which date? (YYYY-MM-DD)', new Date(Date.now() - 7 * 864e5).toISOString().slice(0, 10))
  if (!d) return
  await attempt(async () => {
    const { queued } = await api.calculations.backfill(p.id, new Date(d).toISOString())
    window.alert(`${queued} samples are being worked through.`)
  })
}
function describe(s: CalcSpec) {
  if (s.kind === 'geofence') return `zones: ${s.zones?.map((z) => z.name).join(', ')}`
  return (s.outputs ?? []).map((o) => `${o.stream ?? o.attribute} = ${o.fn ? `${o.fn} of ` : ''}${o.expr || '1'}`).join('; ')
}
const from = (s: CalcSpec) =>
  s.source.resourceId ? (deviceName.value.get(s.source.resourceId) ?? 'one resource') : formatLabels(s.source.labels)
const to = (s: CalcSpec) => (!s.to ? 'itself' : s.to.resourceId ? 'one resource' : `${s.to.kind}s with the same ${s.to.label}`)
</script>

<template>
  <h1>Calculations</h1>
  <p>
    A calculation works out new values as data comes in: a formula over a device's streams and attributes, one figure for
    many devices, or whether something is inside an area. For averages over time, use a <RouterLink to="/flows">flow</RouterLink>.
  </p>
  <label class="inline">
    Workspace
    <select v-model="current"><option v-for="w in workspaces" :key="w.id" :value="w.id">{{ w.name }}</option></select>
  </label>
  <p v-if="waiting" class="hint">{{ waiting }} changes are waiting to be worked through.</p>
  <p v-if="error" class="error">{{ error }}</p>

  <button v-if="canEdit && !open" class="gap" @click="open = true">New calculation</button>
  <form v-if="canEdit && open" class="card form" @submit.prevent="save">
    <label>Name <input v-model="name" required placeholder="Dew point" /></label>
    <template v-if="!asJson">
      <label>
        Kind
        <select :value="spec.kind" @change="setKind(($event.target as HTMLSelectElement).value as CalcSpec['kind'])">
          <option value="expression">Formula</option>
          <option value="rollup">Combine many devices</option>
          <option value="geofence">Geofence</option>
        </select>
      </label>
      <SourcePicker v-model="spec.source" :devices="devices" />

      <template v-if="spec.kind !== 'geofence'">
        <div class="full">
          <div class="field">Results</div>
          <div v-for="(o, i) in spec.outputs" :key="i" class="binding">
            <select :value="o.attribute !== undefined ? 'attribute' : 'stream'" aria-label="Stream or attribute" @change="setOutput(i, $event)">
              <option value="stream">stream</option>
              <option value="attribute">attribute</option>
            </select>
            <input v-if="o.attribute !== undefined" v-model.trim="o.attribute" required aria-label="Attribute" placeholder="status" />
            <input v-else v-model.trim="o.stream" required aria-label="Stream" placeholder="dew_point" />
            =
            <template v-if="spec.kind === 'rollup'">
              <select v-model="o.fn" aria-label="How to combine"><option v-for="f in FNS" :key="f">{{ f }}</option></select> of
            </template>
            <input
              v-model="o.expr"
              class="code grow"
              :required="o.fn !== 'count'"
              aria-label="Formula"
              :placeholder="spec.kind === 'rollup' ? 'temperature' : 'temperature - (100 - humidity) / 5'"
            />
            <button type="button" class="link" :disabled="spec.outputs!.length === 1" @click="spec.outputs!.splice(i, 1)">Remove</button>
          </div>
          <button
            type="button"
            class="secondary small"
            @click="spec.outputs!.push({ stream: '', expr: '', ...(spec.kind === 'rollup' ? { fn: 'avg' } : {}) })"
          >
            Add a result
          </button>
        </div>
        <p class="hint full">
          Use the names of the device's streams directly, with <code>+ - * / %</code>, comparisons, <code>and or not</code>,
          <code>a ? b : c</code>, and functions such as <code>round</code>, <code>max</code>, <code>coalesce</code>. A result
          with a missing value is left out. Add inputs for attributes, other names, recent values or other devices.
        </p>
        <div class="full"><div class="field">Inputs</div><InputsEditor v-model="spec.inputs" /></div>
        <label class="wide">
          {{ spec.kind === 'rollup' ? 'Only include devices where' : 'Only when' }}
          <input v-model="spec.when" class="code" placeholder="online == true" />
        </label>
        <label>Write to <TargetPicker v-model="spec.to" self="the device itself" :required="spec.kind === 'rollup'" /></label>
        <label v-if="spec.kind === 'rollup'">At most every <input v-model="spec.every" size="6" placeholder="10s" /></label>
      </template>

      <template v-else>
        <template v-if="spec.position">
          <label>Latitude stream <input v-model.trim="spec.position.lat" required /></label>
          <label>Longitude stream <input v-model.trim="spec.position.lon" required /></label>
        </template>
        <div class="full">
          <div class="field">Zones</div>
          <div v-for="(z, i) in spec.zones" :key="i" class="binding">
            <input v-model.trim="z.name" required size="10" placeholder="yard" aria-label="Zone name" />
            <select :value="z.attribute !== undefined ? 'attribute' : 'shapes'" aria-label="Where the shape comes from" @change="setZoneFrom(i, $event)">
              <option value="shapes">drawn here</option>
              <option value="attribute">from an attribute</option>
            </select>
            <template v-if="z.attribute !== undefined">
              <input v-model.trim="z.attribute" required placeholder="perimeter" aria-label="Attribute" /> of
              <TargetPicker v-model="z.from" self="itself" />
            </template>
            <JsonInput v-else v-model="z.shapes" class="grow" :rows="2" required placeholder='[{"circle": {"lat": 44.65, "lon": -63.57, "radius": 200}}, {"polygon": [[44.1, -63.2], …]}]' />
            <button type="button" class="link" :disabled="spec.zones!.length === 1" @click="spec.zones!.splice(i, 1)">Remove</button>
          </div>
          <button type="button" class="secondary small" @click="spec.zones!.push({ name: '', shapes: [] })">Add a zone</button>
        </div>
        <p class="hint full">
          Each zone writes <code>zone.inside</code> (1 or 0) and <code>zone.event</code> (entered or left). Polygon corners are
          [latitude, longitude].
        </p>
      </template>
    </template>
    <label v-else class="full">Definition <textarea v-model="json" rows="18" spellcheck="false" required /></label>

    <TrialPanel :devices="devices" :run="test" :condition="!!spec.when && spec.kind === 'expression'" />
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
        <td>{{ to(p.spec) }}</td>
        <td>
          {{ when(p.lastRunAt) || 'not yet' }}
          <div v-if="p.runs" class="hint">{{ p.runs.toLocaleString() }} run{{ p.runs === 1 ? '' : 's' }}</div>
          <div v-if="p.lastError" class="error">{{ p.lastError }}</div>
        </td>
        <td v-if="canEdit" class="actions">
          <button class="small" @click="edit(p)">Edit</button>
          <button v-if="p.spec.kind !== 'rollup' && p.enabled" class="small" @click="backfill(p)">Backfill</button>
          <button class="small" @click="toggle(p)">{{ p.enabled ? 'Pause' : 'Resume' }}</button>
          <button class="danger small" @click="remove(p)">Delete</button>
        </td>
      </tr>
      <tr v-if="!list.length"><td colspan="5" class="empty">No calculations yet.</td></tr>
    </tbody>
  </table>
</template>
