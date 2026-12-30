<script setup lang="ts">
import type { CalcSpec, Device } from '../api'
import { blankCalculation } from '../processing'
import InputsEditor from './InputsEditor.vue'
import JsonInput from './JsonInput.vue'
import SourcePicker from './SourcePicker.vue'
import QualityFields from './QualityFields.vue'
import TargetPicker from './TargetPicker.vue'

// The settings of a calculation, as fields inside a form.
defineProps<{ devices: Device[] }>()
const spec = defineModel<CalcSpec>({ required: true })

const FNS = ['avg', 'min', 'max', 'sum', 'count', 'distinct', 'median', 'stddev']
function setKind(kind: CalcSpec['kind']) {
  const s = spec.value
  if (kind === 'geofence')
    spec.value = { kind, source: s.source, position: { lat: 'latitude', lon: 'longitude' }, zones: [{ name: '', shapes: [] }] }
  else if (kind === 'levels')
    spec.value = {
      kind,
      source: s.source,
      inputs: s.inputs,
      levels: { value: '', stream: '', clearAfter: '15m', steps: [{ name: 'advisory' }, { name: 'warning' }] },
    }
  else if (kind === 'quality') spec.value = { kind, source: s.source, quality: s.quality ?? { streams: {} } }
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
      <option value="levels">Warning levels</option>
      <option value="quality">Quality checks</option>
    </select>
  </label>
  <SourcePicker v-model="spec.source" :devices="devices" />

  <template v-if="spec.kind === 'levels' && spec.levels">
    <label class="wide">Value <input v-model="spec.levels.value" class="code" required placeholder="wind_gust" /></label>
    <label>Write to stream <input v-model.trim="spec.levels.stream" required placeholder="wind_level" /></label>
    <label>
      Severe when it is
      <select :value="spec.levels.below ? 'low' : 'high'" @change="spec.levels.below = ($event.target as HTMLSelectElement).value === 'low' || undefined">
        <option value="high">high, like wind</option>
        <option value="low">low, like visibility</option>
      </select>
    </label>
    <div class="full">
      <div class="field">Levels, least severe first</div>
      <div v-for="(l, i) in spec.levels.steps" :key="i" class="binding">
        {{ i + 1 }}
        <input v-model.trim="l.name" required size="12" placeholder="advisory" aria-label="Name" />
        starts at
        <input v-model.number="l.at" type="number" step="any" required style="width: 7em" aria-label="Starts at" />
        and ends {{ spec.levels.below ? 'above' : 'below' }}
        <input v-model.number="l.clear" type="number" step="any" style="width: 7em" :placeholder="l.at === undefined ? '' : String(l.at)" aria-label="Ends at" />
        <button type="button" class="link" :disabled="spec.levels.steps.length === 1" @click="spec.levels.steps.splice(i, 1)">Remove</button>
      </div>
      <button type="button" class="secondary small" @click="spec.levels.steps.push({ name: '' })">Add a level</button>
    </div>
    <label>Start after <input v-model="spec.levels.raiseAfter" size="6" placeholder="at once" /></label>
    <label>End after <input v-model="spec.levels.clearAfter" size="6" placeholder="at once" /></label>
    <p class="hint full">
      The stream gets 0 for no level, then 1, 2 and so on, and <code>{{ spec.levels.stream || 'stream' }}.name</code> the level's name.
      Limits that end a level further back than they start it, and times such as 15m, keep a value near a limit from
      switching it on and off.
    </p>
    <div class="full"><div class="field">Inputs</div><InputsEditor v-model="spec.inputs" /></div>
  </template>

  <QualityFields v-else-if="spec.kind === 'quality' && spec.quality" v-model="spec.quality" />

  <template v-else-if="spec.kind !== 'geofence'">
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
    <details class="hint full">
      <summary>Functions for air, water and sea</summary>
      Air: <code>aqhi(o3, no2, pm25)</code>, <code>aqhiSmoke(pm25)</code>, <code>nowcast(pm25)</code>, <code>aqi('pm25', value)</code>.
      Water: <code>oxygenSaturation(temp, salinity, pressure)</code>, <code>salinity(conductivity, temp)</code>,
      <code>freeAmmonia(total, ph, temp)</code>, <code>waterQuality(values, lowest, highest, ...)</code>.
      Sea: <code>seaState(height)</code>, <code>waveSteepness(height, period)</code>, <code>icing(wind, air, water)</code>.
      Fields and barns: <code>wetBulb(air, humidity)</code>, <code>dewPoint(air, humidity)</code>, <code>vpd(air, humidity)</code>, <code>thi(air, humidity)</code>, <code>degreeDays(low, high, base, cap)</code>, <code>cornHeatUnits(low, high)</code>.
      Their units are in the README. The starter packs Air quality, Water quality and Met-ocean show them in use.
    </details>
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
