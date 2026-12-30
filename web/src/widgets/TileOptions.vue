<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Control, Loop, Threshold, Widget, WidgetOptions } from '../api'
import { parseRules } from './diagram'
import { COMPARE } from './timerange'

// Settings of chart, gauge, status, map and control tiles.
const props = defineProps<{ widget: Widget }>()
const emit = defineEmits<{ change: [] }>()
const o = computed(() => props.widget.options ?? {})
function set(patch: Partial<WidgetOptions>) {
  props.widget.options = { ...props.widget.options, ...patch }
  emit('change')
}
const val = (e: Event) => (e.target as HTMLInputElement).value
const num = (e: Event) => (val(e) === '' ? undefined : Number(val(e)))
const flag = (e: Event) => (e.target as HTMLInputElement).checked || undefined

const limits = computed(() => o.value.thresholds ?? [])
const setLimit = (i: number, patch: Partial<Threshold>) => set({ thresholds: limits.value.map((t, j) => (j === i ? { ...t, ...patch } : t)) })
const toggleRight = (s: string) => {
  const r = o.value.right ?? []
  set({ right: r.includes(s) ? r.filter((x) => x !== s) : [...r, s] })
}

const ruleError = computed(() => {
  try {
    parseRules(o.value.rules)
    return ''
  } catch (e) {
    return (e as Error).message
  }
})

const WIND = [['Speed', 'wind_speed'], ['Direction', 'wind_direction'], ['Gust, if there is one', 'wind_gust']] as const
function setStream(i: number, name: string) {
  const list = WIND.map((_, j) => (j === i ? name : (props.widget.streams?.[j] ?? '')))
  while (list.length && !list[list.length - 1]) list.pop()
  props.widget.streams = list
  emit('change')
}

const AGES = ['value', 'gauge', 'status', 'table', 'map', 'diagram', 'control', 'loop']
const loop = computed<Loop>(() => o.value.loop ?? { value: '', setpoint: '' })
const setLoop = (patch: Partial<Loop>) => set({ loop: { ...loop.value, ...patch } })
const LOOP: [keyof Loop, string, string][] = [['value', 'Measured value', 'level'], ['setpoint', 'Setpoint', 'level_setpoint'], ['output', 'Output', 'valve_output']]
const CHANGE = { setpoint: 'the setpoint', mode: 'automatic or manual', output: 'the output, in manual' } as const
const toggleChange = (k: keyof typeof CHANGE, on: boolean) => setLoop({ change: (Object.keys(CHANGE) as (keyof typeof CHANGE)[]).filter((x) => (x === k ? on : loop.value.change?.includes(x))) })
const controls = computed(() => o.value.controls ?? [])
const setControl = (i: number, patch: Partial<Control>) => set({ controls: controls.value.map((c, j) => (j === i ? { ...c, ...patch } : c)) })
// Params are typed as text and kept once they are valid JSON.
const drafts = ref<Record<number, string>>({})
watch(() => props.widget.id, () => (drafts.value = {}))
const paramsBad = (i: number) => {
  const t = drafts.value[i]?.trim()
  if (!t) return false
  try {
    const v = JSON.parse(t)
    return controls.value[i]?.target !== 'attribute' && (v === null || typeof v !== 'object' || Array.isArray(v))
  } catch {
    return true
  }
}
function setParams(i: number, text: string) {
  drafts.value[i] = text
  if (!text.trim()) setControl(i, { params: undefined })
  else if (!paramsBad(i)) setControl(i, { params: JSON.parse(text) })
}
function removeControl(i: number) {
  drafts.value = {}
  set({ controls: controls.value.filter((_, j) => j !== i) })
}
</script>

<template>
  <template v-if="widget.type === 'chart'">
    <div class="row">
      <label>
        Drawn as
        <select :value="o.style || 'line'" @change="set({ style: val($event) })">
          <option value="line">Lines</option>
          <option value="area">Areas</option>
          <option value="bar">Bars</option>
          <option value="category">Category bars</option>
        </select>
      </label>
      <label v-if="o.style !== 'category' || o.stack">
        {{ o.style === 'category' ? 'One bar per' : 'One point per' }}
        <select :value="o.bucket ?? ''" @change="set({ bucket: val($event) || undefined })">
          <option value="">Automatic</option>
          <option v-for="[b, name] in [['1m', 'minute'], ['5m', '5 minutes'], ['15m', '15 minutes'], ['1h', 'hour'], ['6h', '6 hours'], ['24h', 'day'], ['168h', 'week']]" :key="b" :value="b">{{ name }}</option>
          <option v-if="o.bucket && !['1m', '5m', '15m', '1h', '6h', '24h', '168h'].includes(o.bucket)" :value="o.bucket">{{ o.bucket }}</option>
        </select>
      </label>
    </div>
    <label v-if="o.style === 'category'">
      Bars
      <select :value="o.stack ? 'time' : 'total'" @change="set({ stack: val($event) === 'time' || undefined })">
        <option value="total">One for each category</option>
        <option value="time">Over time, split by category</option>
      </select>
    </label>
    <template v-if="o.style === 'category'">
      <label>
        Categories
        <textarea rows="4" placeholder='>= 17 red "Gale", >= 10 orange "Strong", default green "Calm to fresh"' :value="o.rules" @input="set({ rules: val($event) || undefined })"></textarea>
      </label>
      <span v-if="ruleError" class="error">{{ ruleError }}</span>
      <p v-else class="hint">
        The first one that fits a reading wins, also for text: = ice red "Ice". Left empty, each text is a category of its own and numbers are
        sorted into ranges. The bars show how long each lasted.
      </p>
    </template>
    <template v-else>
      <label v-if="(o.style ?? 'line') !== 'line'" class="check"><input type="checkbox" :checked="o.stack" @change="set({ stack: flag($event) })" /> Stack the series</label>
      <label v-if="!o.stack || (o.style ?? 'line') === 'line'">
        Compare with
        <select :value="o.compare ?? ''" @change="set({ compare: val($event) || undefined })">
          <option v-for="(name, c) in COMPARE" :key="c" :value="c">{{ name }}</option>
        </select>
      </label>
      <div class="row">
        <label>Scale from <input type="number" step="any" class="num" :value="o.min" placeholder="auto" @input="set({ min: num($event) })" /></label>
        <label>to <input type="number" step="any" class="num" :value="o.max" placeholder="auto" @input="set({ max: num($event) })" /></label>
      </div>
      <fieldset v-if="(widget.streams?.length ?? 0) > 1 && !(o.stack && o.style !== 'line')">
        <legend>Use a right-hand scale for</legend>
        <label v-for="s in widget.streams" :key="s" class="check"><input type="checkbox" :checked="o.right?.includes(s)" @change="toggleRight(s)" /> {{ s }}</label>
        <label v-if="o.right?.length">Its unit <input size="5" :value="o.rightUnit" @input="set({ rightUnit: val($event) || undefined })" /></label>
      </fieldset>
      <h3>Limit lines</h3>
      <div v-for="(t, i) in limits" :key="i" class="binding">
        <input type="number" step="any" class="num" aria-label="Value" :value="t.value" @input="setLimit(i, { value: num($event) ?? 0 })" />
        <input size="8" placeholder="Name" aria-label="Name" :value="t.label" @input="setLimit(i, { label: val($event) || undefined })" />
        <input type="color" aria-label="Colour" :value="t.color || '#52606d'" @input="setLimit(i, { color: val($event) })" />
        <button class="link" type="button" @click="set({ thresholds: limits.filter((_, j) => j !== i) })">Remove</button>
      </div>
      <button v-if="limits.length < 10" class="small" type="button" @click="set({ thresholds: [...limits, { value: 0 }] })">Add limit line</button>
    </template>
  </template>

  <template v-if="widget.type === 'table'">
    <div class="row">
      <label>One row per label <input size="10" placeholder="each device" :value="o.groupBy" @input="set({ groupBy: val($event).trim() || undefined })" /></label>
      <label v-if="o.groupBy">
        Numbers show
        <select :value="o.fn ?? ''" @change="set({ fn: val($event) || undefined })">
          <option value="">Average</option>
          <option value="min">Minimum</option>
          <option value="max">Maximum</option>
          <option value="sum">Sum</option>
        </select>
      </label>
    </div>
    <p v-if="o.groupBy" class="hint">Devices with the same {{ o.groupBy }} are added up into one row.</p>
  </template>

  <template v-if="widget.type === 'gauge'">
    <label>
      Drawn as
      <select :value="o.style || 'dial'" @change="set({ style: val($event) })">
        <option value="dial">Dial</option>
        <option value="bar">Bar</option>
        <option value="wind">Wind dial</option>
      </select>
    </label>
    <template v-if="o.style === 'wind'">
      <label v-for="([name, eg], i) in WIND" :key="name">{{ name }} <input size="18" :placeholder="eg" :value="widget.streams?.[i]" @input="setStream(i, val($event).trim())" /></label>
      <p class="hint">Streams of the wind. The direction is where the wind comes from, in degrees: 0 or 360 is north, 90 is east.</p>
    </template>
    <div v-else class="row">
      <label>From <input type="number" step="any" class="num" :value="o.min" placeholder="0" @input="set({ min: num($event) })" /></label>
      <label>to <input type="number" step="any" class="num" :value="o.max" placeholder="100" @input="set({ max: num($event) })" /></label>
    </div>
  </template>

  <template v-if="widget.type === 'map'">
    <div class="row">
      <label>Latitude <input size="9" placeholder="automatic" :value="o.lat" @input="set({ lat: val($event).trim() || undefined })" /></label>
      <label>Longitude <input size="9" placeholder="automatic" :value="o.lon" @input="set({ lon: val($event).trim() || undefined })" /></label>
    </div>
    <p class="hint">Automatic finds streams or attributes named latitude and longitude (or lat and lon).</p>
    <label class="check"><input type="checkbox" :checked="o.trail" @change="set({ trail: flag($event) })" /> Draw where devices have been (first 10)</label>
    <label class="check"><input type="checkbox" :checked="o.incidents" @change="set({ incidents: flag($event) })" /> Also show open incidents</label>
    <label class="check"><input type="checkbox" :checked="o.radar" @change="set({ radar: flag($event) })" /> Weather radar on top (North America)</label>
    <label class="check"><input type="checkbox" :checked="o.alerts" @change="set({ alerts: flag($event) })" /> Official weather alerts, as chosen under Weather</label>
  </template>

  <label v-if="['map', 'table'].includes(widget.type) && widget.source.labels" class="check"><input type="checkbox" :checked="o.assets" @change="set({ assets: flag($event) })" /> Also show assets with these labels, such as stretches of road or fields</label>

  <label v-if="widget.type === 'chart' && o.style === 'category'">
    A reading counts for at most <input size="6" placeholder="automatic" :value="o.staleAfter" @input="set({ staleAfter: val($event).trim() || undefined })" />
    <span class="hint">Then the category is unknown until the next reading, such as 15m or 24h. Make it long for a device that only reports changes.</span>
  </label>
  <label v-if="AGES.includes(widget.type)">
    Old after <input size="6" placeholder="as the dashboard" :value="o.staleAfter" @input="set({ staleAfter: val($event).trim() || undefined })" />
    <span class="hint">An older reading is shown as old, such as 90s, 15m or 24h.</span>
  </label>

  <template v-if="['gauge', 'status', 'map'].includes(widget.type)">
    <label>
      Colour rules{{ widget.type === 'map' ? ' for the first stream' : o.style === 'wind' ? ' for the speed' : '' }}
      <textarea rows="3" placeholder='> 80 red "Too hot", > 60 orange "Warm", default green "Fine"' :value="o.rules" @input="set({ rules: val($event) || undefined })"></textarea>
    </label>
    <span v-if="ruleError" class="error">{{ ruleError }}</span>
    <p v-else class="hint">The first rule that fits wins. Words in quotes are optional.</p>
  </template>

  <label v-if="widget.type === 'camera' && !widget.source.labels" class="check">
    <input type="checkbox" :checked="!!o.live" @change="set({ live: flag($event) })" /> Show live video, for cameras that an edge node reaches over ONVIF
  </label>

  <template v-if="widget.type === 'loop'">
    <h3>Streams</h3>
    <label v-for="[k, name, eg] in LOOP" :key="k">{{ name }} <input size="14" :placeholder="eg" :value="loop[k]" @input="setLoop({ [k]: val($event).trim() || (k === 'output' ? undefined : '') })" /></label>
    <label>On in
      <select :value="loop.manual !== undefined ? 'manual' : 'auto'" @change="setLoop(val($event) === 'manual' ? { manual: loop.auto ?? '', auto: undefined } : { auto: loop.manual ?? '', manual: undefined })">
        <option value="auto">automatic</option>
        <option value="manual">manual</option>
      </select>
      <input size="10" placeholder="auto" aria-label="Stream of the mode" :value="loop.manual ?? loop.auto" @input="setLoop({ [loop.manual !== undefined ? 'manual' : 'auto']: val($event).trim() })" />
    </label>
    <div class="row">
      <label>From <input type="number" step="any" class="num" placeholder="0" :value="loop.min" @input="setLoop({ min: num($event) })" /></label>
      <label>to <input type="number" step="any" class="num" placeholder="100" :value="loop.max" @input="setLoop({ max: num($event) })" /></label>
    </div>
    <label>Unit <input size="4" :value="o.unit" @input="set({ unit: val($event) || undefined })" /></label>
    <div v-if="loop.output" class="row">
      <label>Output from <input type="number" step="any" class="num" placeholder="0" :value="loop.outputMin" @input="setLoop({ outputMin: num($event) })" /></label>
      <label>to <input type="number" step="any" class="num" placeholder="100" :value="loop.outputMax" @input="setLoop({ outputMax: num($event) })" /></label>
    </div>
    <label v-if="loop.output">Its unit <input size="4" placeholder="%" :value="loop.outputUnit" @input="setLoop({ outputUnit: val($event) || undefined })" /></label>
    <fieldset class="stack">
      <legend>People may change</legend>
      <label v-for="(name, k) in CHANGE" :key="k" class="check"><input type="checkbox" :checked="loop.change?.includes(k)" @change="toggleChange(k, !!flag($event))" /> {{ name }}</label>
      <label class="check"><input type="checkbox" :checked="loop.reason" @change="setLoop({ reason: flag($event) })" /> Ask why, for the operator log</label>
    </fieldset>
    <p class="hint">These points need writable: true on the edge node, and people need permission to send commands. The trend shows in tiles of 4 rows or more.</p>
  </template>

  <template v-if="widget.type === 'control'">
    <div v-for="(c, i) in controls" :key="i" class="control-form">
      <div class="binding">
        <select aria-label="Kind" :value="c.kind" @change="setControl(i, { kind: val($event) as Control['kind'] })">
          <option value="button">Button</option>
          <option value="switch">Switch</option>
          <option value="number">Number</option>
        </select>
        <input size="12" placeholder="Label" aria-label="Label" :value="c.label" @input="setControl(i, { label: val($event) })" />
        <button class="link" type="button" @click="removeControl(i)">Remove</button>
      </div>
      <div class="binding">
        <select aria-label="What it does" :value="c.target ?? 'command'" @change="setControl(i, { target: val($event) as Control['target'] })">
          <option value="command">sends the command</option>
          <option value="attribute">sets the shared attribute</option>
        </select>
        <input size="10" :placeholder="c.target === 'attribute' ? 'key' : 'command'" aria-label="Name" :value="c.name" @input="setControl(i, { name: val($event).trim() })" />
      </div>
      <div class="binding">
        <input
          v-if="c.kind === 'button' || c.target !== 'attribute'"
          size="18"
          aria-label="Parameters"
          :placeholder="c.target === 'attribute' ? 'value to set, as JSON' : 'parameters: {&quot;speed&quot;: 2}'"
          :value="drafts[i] ?? (c.params === undefined ? '' : JSON.stringify(c.params))"
          @input="setParams(i, val($event))"
        />
        <input v-if="c.kind !== 'button' && c.target !== 'attribute'" size="8" placeholder="value" title="The parameter that carries the value" aria-label="Value parameter" :value="c.param" @input="setControl(i, { param: val($event).trim() || undefined })" />
        <span v-if="paramsBad(i)" class="error">{{ c.target === 'attribute' ? 'Not valid JSON' : 'Not a JSON object' }}</span>
      </div>
      <div v-if="c.kind !== 'button'" class="binding">
        <input size="18" placeholder="stream that shows the state" aria-label="State stream" :value="c.stream" @input="setControl(i, { stream: val($event).trim() || undefined })" />
      </div>
      <div v-if="c.kind === 'number'" class="binding">
        <input type="number" step="any" class="num" placeholder="min" aria-label="Minimum" :value="c.min" @input="setControl(i, { min: num($event) })" />
        <input type="number" step="any" class="num" placeholder="max" aria-label="Maximum" :value="c.max" @input="setControl(i, { max: num($event) })" />
        <input size="4" placeholder="unit" aria-label="Unit" :value="c.unit" @input="setControl(i, { unit: val($event) || undefined })" />
      </div>
      <label class="check"><input type="checkbox" :checked="c.confirm" @change="setControl(i, { confirm: flag($event) })" /> Ask first</label>
      <label class="check"><input type="checkbox" :checked="c.reason" :disabled="c.target === 'attribute'" @change="setControl(i, { reason: flag($event) })" /> Ask why, for the operator log</label>
      <label v-if="c.target !== 'attribute'" title="A command that the device has not collected by then is dropped, so that it does nothing by surprise later">Give up after <input size="5" placeholder="1h" aria-label="Give up after" :value="c.ttl" @input="setControl(i, { ttl: val($event).trim() || undefined })" /></label>
    </div>
    <button v-if="controls.length < 12" class="small" type="button" @click="set({ controls: [...controls, { label: '', kind: 'button', target: 'command', name: '', confirm: true, ttl: '1m' }] })">Add control</button>
    <p class="hint">People need permission to send commands or set attributes on the device; others see an error.</p>
  </template>
</template>
