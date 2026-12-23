<script setup lang="ts">
import type { CalcSpec, Device } from '../api'
import { blankCalculation } from '../processing'
import InputsEditor from './InputsEditor.vue'
import JsonInput from './JsonInput.vue'
import SourcePicker from './SourcePicker.vue'
import TargetPicker from './TargetPicker.vue'

// The settings of a calculation, as fields inside a form.
defineProps<{ devices: Device[] }>()
const spec = defineModel<CalcSpec>({ required: true })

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
      outputs: (s.outputs ?? blankCalculation().outputs!).map((o) => ({ ...o, fn: kind === 'rollup' ? (o.fn ?? 'avg') : undefined })),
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
</script>

<template>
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
