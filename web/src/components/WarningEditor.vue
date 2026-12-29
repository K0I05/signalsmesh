<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { api, type Point, type WarningAction, type WarningCondition, type WarningInput, type WarningLevel, type WarningResponse, type WarningSpec } from '../api'
import { ACTIONS, COMBINE, LIMITS, LOST, OPS, PERIOD, isNew, keyFor, newCondition, newInput, newLevel, newResponse, needText } from '../warning'
import JsonInput from './JsonInput.vue'
import LabelsInput from './LabelsInput.vue'
import MinutesInput from './MinutesInput.vue'

// The logic of a warning: what it looks at, what makes each level start and
// end, and what the equipment does then. In a template there are no devices
// to pick, so its responses go to parts and labels.
interface Part { key: string; name: string; items?: { id: string; name: string; kind?: string; labels?: Record<string, string> }[] }
const w = defineModel<WarningSpec>({ required: true })
const props = defineProps<{ parts: Part[]; template?: boolean }>()
const id = useId()

const tab = ref<'inputs' | 'levels' | 'does'>('inputs')
const itemsOf = (part?: string) => props.parts.find((p) => p.key === part)?.items ?? []

// What the devices of a part send, to pick from.
const sends = ref<Record<string, Record<string, Point>>>({})
watch(() => props.parts.map((p) => p.items?.map((i) => i.id).join()).join('/'), async () => {
  for (const p of props.parts) {
    const some = (p.items ?? []).filter((i) => i.kind !== 'asset').slice(0, 5)
    const got = await Promise.all(some.map((i) => api.latest(i.id).catch(() => ({}))))
    sends.value[p.key] = Object.assign({}, ...got.reverse())
  }
}, { immediate: true })
const streamsOf = (part: string) => Object.keys(sends.value[part] ?? {}).sort()
const sample = (i: WarningInput) => {
  const v = sends.value[i.part]?.[i.stream]?.value
  return v === undefined || v === null ? '' : `is ${String(v).slice(0, 40)} now`
}

// ---- keys follow the first name something gets ----
function nameInput(i: WarningInput) {
  if (!isNew(i.key) || !(i.name || i.stream)) return
  const old = i.key
  i.key = keyFor(i.stream || i.name || '', 'input', w.value.inputs.filter((x) => x !== i).map((x) => x.key))
  for (const l of w.value.levels) for (const g of l.any) for (const c of g.of) if (c.input === old) c.input = i.key
}
function nameLevel(l: WarningLevel) {
  if (!isNew(l.key) || !l.name) return
  const old = l.key
  l.key = keyFor(l.name, 'level', w.value.levels.filter((x) => x !== l).map((x) => x.key))
  for (const r of w.value.responses ?? []) r.levels = r.levels.map((k) => (k === old ? l.key : k))
}
function dropInput(n: number) {
  w.value.inputs.splice(n, 1)
}
function dropLevel(n: number) {
  const [l] = w.value.levels.splice(n, 1)
  for (const r of w.value.responses ?? []) r.levels = r.levels.filter((k) => k !== l!.key)
}
function moveLevel(n: number, by: number) {
  const [l] = w.value.levels.splice(n, 1)
  w.value.levels.splice(n + by, 0, l!)
}

// ---- inputs ----
const isPeriod = (i: WarningInput) => !!i.over
function setPeriod(i: WarningInput, on: boolean) {
  i.over = on ? '600s' : undefined
  i.fn = on ? 'avg' : undefined
}
const inputLabel = (i: WarningInput) => i.name || i.stream || 'New input'

// ---- conditions ----
const kindOf = (c: WarningCondition) => (c.expr !== undefined ? '=' : (c.input ?? ''))
function setKind(g: { of: WarningCondition[] }, n: number, v: string) {
  const c = g.of[n]!
  if (v === '=') g.of[n] = { expr: '' }
  else if (c.expr !== undefined) g.of[n] = newCondition(v)
  else c.input = v
}
function setOp(c: WarningCondition, op: WarningCondition['op']) {
  c.op = op
  if (!LIMITS.includes(op!)) c.end = undefined
  setValue(c, Array.isArray(c.value) ? c.value.join(', ') : String(c.value ?? ''))
}
const typed = (t: string) => (t.trim() !== '' && Number.isFinite(Number(t)) ? Number(t) : t.trim())
function setValue(c: WarningCondition, text: string) {
  c.value = c.op === 'in' ? text.split(',').map(typed).filter((v) => v !== '') : c.op === 'contains' ? text : typed(text)
}
const isLimit = (c: WarningCondition) => !!c.op && LIMITS.includes(c.op)
const number = (v: string) => (v === '' ? undefined : Number(v))

// ---- responses ----
const responses = computed(() => (w.value.responses ??= []))
const FOR: Record<WarningAction, RegExp> = { message: /sign|dms|vms/i, beacon: /beacon|flash/i, camera: /cam/i, snapshot: /cam/i, command: /./, email: /./ }
const partFor = (a: WarningAction) => props.parts.find((p) => FOR[a].test(`${p.key} ${p.name}`))?.key ?? props.parts[0]?.key ?? ''
function setAction(r: WarningResponse, action: WarningAction) {
  const n = responses.value.indexOf(r)
  responses.value[n] = {
    key: r.key, name: r.name, levels: r.levels, action, ...(action === 'email' ? { emails: [] } : { part: r.part && FOR[action].test(r.part) ? r.part : partFor(action), devices: r.devices, labels: r.labels }),
    ...(action === 'message' ? { text: r.text ?? '' } : {}), ...(action === 'command' ? { command: '', params: {} } : {}), ...(action === 'camera' ? { preset: '' } : {}),
  }
}
function addResponse() {
  const r = newResponse(w.value.levels.slice(-1).map((l) => l.key), partFor('message'))
  r.key = keyFor('response', 'response', responses.value.map((x) => x.key))
  responses.value.push(r)
}
function copyResponse(n: number) {
  const r: WarningResponse = JSON.parse(JSON.stringify(responses.value[n]))
  r.key = keyFor(r.key.replace(/_\d+$/, ''), 'response', responses.value.map((x) => x.key))
  responses.value.splice(n + 1, 0, r)
}
const picks = (r: WarningResponse) => (r.devices?.length ? 'some' : 'all')
const setPicks = (r: WarningResponse, v: string) => (r.devices = v === 'some' ? itemsOf(r.part).slice(0, 1).map((i) => i.id) : undefined)
function pickDevice(o: { devices?: string[] }, device: string, on: boolean) {
  const left = (o.devices ?? []).filter((d) => d !== device)
  o.devices = on ? [...left, device] : left.length ? left : undefined
}
const insert = (r: WarningResponse, key: string) => (r.text = `${r.text ?? ''}{{${key}}}`)
const problems = computed(() => {
  const out: string[] = []
  const keys = w.value.inputs.map((i) => i.key)
  for (const l of w.value.levels) if (l.any.some((g) => g.of.some((c) => c.expr === undefined && !keys.includes(c.input ?? '')))) out.push(`${l.name || 'A level'} has a condition without an input.`)
  for (const r of responses.value) if (!r.levels.length) out.push(`“${r.name || r.text || ACTIONS[r.action]}” has no level.`)
  return out
})
</script>

<template>
  <div class="full warning-editor">
    <div class="tabs" role="tablist">
      <button type="button" role="tab" :aria-selected="tab === 'inputs'" @click="tab = 'inputs'">1. What it looks at <small>{{ w.inputs.length }}</small></button>
      <button type="button" role="tab" :aria-selected="tab === 'levels'" @click="tab = 'levels'">2. When it warns <small>{{ w.levels.length }}</small></button>
      <button type="button" role="tab" :aria-selected="tab === 'does'" @click="tab = 'does'">3. What it does <small>{{ responses.length }}</small></button>
    </div>

    <section v-if="tab === 'inputs'">
      <p class="hint">Each input is one value, from one device or from several. Conditions and messages use it.</p>
      <div v-for="(i, n) in w.inputs" :key="n" class="step">
        <div class="step-head">
          <strong>{{ inputLabel(i) }}</strong>
          <span class="hint">{{ sample(i) }}</span>
          <button v-if="w.inputs.length > 1" type="button" class="link" @click="dropInput(n)">Remove</button>
        </div>
        <div class="step-body">
          <label>From <select v-model="i.part" required @change="i.devices = undefined"><option v-for="p in parts" :key="p.key" :value="p.key">{{ p.name || p.key }}</option></select></label>
          <label>Reading <input v-model.trim="i.stream" required size="18" :list="`${id}-${i.part}`" placeholder="visibility" @change="nameInput(i)" /></label>
          <label>Name <input v-model="i.name" size="14" maxlength="100" :placeholder="i.stream || 'Visibility'" /></label>
          <label>Unit <input v-model="i.unit" size="5" maxlength="20" placeholder="m" /></label>
          <label>Value
            <select :value="isPeriod(i) ? 'period' : 'newest'" @change="setPeriod(i, ($event.target as HTMLSelectElement).value === 'period')">
              <option value="newest">newest reading</option><option value="period">of a period</option>
            </select>
          </label>
          <template v-if="isPeriod(i)">
            <label>As <select v-model="i.fn"><option v-for="(t, k) in PERIOD" :key="k" :value="k">{{ t }}</option></select></label>
            <label>Of the last (min) <MinutesInput v-model="i.over" min="1" required /></label>
          </template>
        </div>
        <details>
          <summary>Several devices, old and missing readings</summary>
          <div class="step-body">
            <fieldset v-if="itemsOf(i.part).length > 1" class="picks"><legend>Only these devices</legend>
              <label v-for="d in itemsOf(i.part)" :key="d.id" class="check"><input type="checkbox" :checked="i.devices?.includes(d.id)" @change="pickDevice(i, d.id, ($event.target as HTMLInputElement).checked)" /> {{ d.name }}</label>
              <span class="hint">None picked: all of them.</span>
            </fieldset>
            <label>Of several devices take <select :value="i.combine ?? 'max'" @change="i.combine = ($event.target as HTMLSelectElement).value as never"><option v-for="(t, k) in COMBINE" :key="k" :value="k">{{ t }}</option></select></label>
            <label>Devices that must send <input :value="i.atLeast ?? 1" type="number" class="num" min="1" max="100" @change="i.atLeast = number(($event.target as HTMLInputElement).value)" /></label>
            <label>Too old after (min) <MinutesInput v-model="i.maxAge" placeholder="15" /></label>
            <label>Without a reading, its conditions <select :value="i.lost ?? 'keep'" @change="i.lost = ($event.target as HTMLSelectElement).value as never"><option v-for="(t, k) in LOST" :key="k" :value="k">{{ t }}</option></select></label>
            <label class="check"><input v-model="i.skipSuspect" type="checkbox" /> Leave out readings that the quality checks doubt</label>
          </div>
        </details>
      </div>
      <button type="button" class="secondary small" @click="w.inputs.push(newInput(parts[0]?.key ?? ''))">Add an input</button>
      <datalist v-for="p in parts" :id="`${id}-${p.key}`" :key="p.key"><option v-for="s in streamsOf(p.key)" :key="s" :value="s" /></datalist>
      <details class="general">
        <summary>Time zone and missing readings</summary>
        <div class="step-body">
          <label>Time zone of hour and weekday <input v-model.trim="w.timezone" size="20" placeholder="UTC" /></label>
          <label>A missing reading counts as before for (min) <MinutesInput v-model="w.keep" placeholder="15" /></label>
        </div>
      </details>
    </section>

    <section v-else-if="tab === 'levels'">
      <p class="hint">From the least severe to the most severe. The most severe level that is met counts.</p>
      <div v-for="(l, n) in w.levels" :key="n" class="step level-step" :class="l.severity">
        <div class="step-head">
          <strong>{{ l.name || 'New level' }}</strong>
          <span class="row">
            <button v-if="n > 0" type="button" class="link" :aria-label="`Move ${l.name} up`" title="Less severe" @click="moveLevel(n, -1)">↑</button>
            <button v-if="n < w.levels.length - 1" type="button" class="link" :aria-label="`Move ${l.name} down`" title="More severe" @click="moveLevel(n, 1)">↓</button>
            <button v-if="w.levels.length > 1" type="button" class="link" @click="dropLevel(n)">Remove</button>
          </span>
        </div>
        <div class="step-body">
          <label>Name <input v-model="l.name" required maxlength="60" placeholder="Ice warning" @change="nameLevel(l)" /></label>
          <label>On the map it is <select v-model="l.severity"><option value="advisory">an advisory</option><option value="warning">a warning</option></select></label>
          <label>Starts after (min) <MinutesInput v-model="l.raiseAfter" placeholder="0" /></label>
          <label>Ends after (min) <MinutesInput v-model="l.clearAfter" placeholder="0" /></label>
        </div>
        <div v-for="(g, k) in l.any" :key="k" class="group">
          <div class="group-head">
            <span>{{ k ? 'or when' : 'It is met when' }}</span>
            <select v-if="g.of.length > 1" :value="g.need ?? 0" aria-label="How many of these" @change="g.need = Number(($event.target as HTMLSelectElement).value) || undefined">
              <option :value="0">all of</option><option v-for="x in g.of.length - 1" :key="x" :value="x">{{ needText(x, g.of.length) }}</option>
            </select>
            <span v-if="g.of.length > 1">these are true</span>
            <button v-if="l.any.length > 1" type="button" class="link" @click="l.any.splice(k, 1)">Remove</button>
          </div>
          <div v-for="(c, m) in g.of" :key="m" class="binding">
            <select :value="kindOf(c)" required aria-label="Input" @change="setKind(g, m, ($event.target as HTMLSelectElement).value)">
              <option v-for="i in w.inputs" :key="i.key" :value="i.key">{{ inputLabel(i) }}</option>
              <option value="=">Expression</option>
            </select>
            <input v-if="c.expr !== undefined" v-model="c.expr" required class="grow" placeholder="visibility < 300 and hour >= 20" aria-label="Expression" />
            <template v-else>
              <select :value="c.op" aria-label="Comparison" @change="setOp(c, ($event.target as HTMLSelectElement).value as never)"><option v-for="(t, o) in OPS" :key="o" :value="o">{{ t }}</option></select>
              <input :value="Array.isArray(c.value) ? c.value.join(', ') : c.value" required size="10" :type="isLimit(c) ? 'number' : 'text'" step="any" :placeholder="c.op === 'in' ? 'wet, ice' : ''" aria-label="Value" @change="setValue(c, ($event.target as HTMLInputElement).value)" />
              <template v-if="isLimit(c)">
                <span class="hint">{{ w.inputs.find((i) => i.key === c.input)?.unit }} and goes on until {{ c.op!.startsWith('l') ? 'above' : 'below' }}</span>
                <input :value="c.end" type="number" step="any" class="num" placeholder="the same" aria-label="Goes on until" @change="c.end = number(($event.target as HTMLInputElement).value)" />
              </template>
            </template>
            <button v-if="g.of.length > 1" type="button" class="link" @click="(g.of.splice(m, 1), g.need && g.need >= g.of.length && (g.need = undefined))">Remove</button>
          </div>
          <button type="button" class="secondary small" @click="g.of.push(newCondition(w.inputs[0]?.key))">Add a condition</button>
        </div>
        <button type="button" class="secondary small" @click="l.any.push({ of: [newCondition(w.inputs[0]?.key)] })">Add another way to meet it</button>
      </div>
      <button type="button" class="secondary small" @click="w.levels.push(newLevel(w.inputs[0]?.key ?? ''))">Add a level</button>
      <p class="hint">An expression can use the inputs, here <code v-for="i in w.inputs.filter((x) => !isNew(x.key))" :key="i.key">{{ i.key }}</code>, and <code>hour</code>, <code>weekday</code> (1 is Monday) and <code>month</code>.</p>
    </section>

    <section v-else>
      <p class="hint">Each response is for some equipment at some levels, so every sign can have words of its own. Messages, beacons, cameras and commands ask a person first, until someone sets them to automatic on the system's page.</p>
      <div v-for="(r, n) in responses" :key="r.key" class="step">
        <div class="step-head">
          <strong>{{ r.name || (r.text && r.action === 'message' ? r.text.replace(/\s*\n\s*/g, ' ') : ACTIONS[r.action]) }}</strong>
          <span class="row"><button type="button" class="link" @click="copyResponse(n)">Copy</button><button type="button" class="link" @click="responses.splice(n, 1)">Remove</button></span>
        </div>
        <div class="step-body">
          <fieldset class="picks"><legend>At these levels</legend>
            <label v-for="l in w.levels" :key="l.key" class="check"><input v-model="r.levels" type="checkbox" :value="l.key" /> {{ l.name || 'New level' }}</label>
          </fieldset>
          <label>Do this <select :value="r.action" @change="setAction(r, ($event.target as HTMLSelectElement).value as WarningAction)"><option v-for="(t, k) in ACTIONS" :key="k" :value="k">{{ t }}</option></select></label>
          <template v-if="r.action !== 'email'">
            <label>With <select v-model="r.part" required @change="r.devices = undefined"><option v-for="p in parts" :key="p.key" :value="p.key">{{ p.name || p.key }}</option></select></label>
            <label v-if="!template && itemsOf(r.part).length > 1">Which <select :value="picks(r)" @change="setPicks(r, ($event.target as HTMLSelectElement).value)"><option value="all">all of them</option><option value="some">some</option></select></label>
            <label v-if="template || r.labels">Only with labels <LabelsInput v-model="r.labels" placeholder="sign=first" /></label>
            <fieldset v-if="!template && r.devices?.length" class="picks full"><legend>Which</legend>
              <label v-for="d in itemsOf(r.part)" :key="d.id" class="check"><input type="checkbox" :checked="r.devices.includes(d.id)" @change="pickDevice(r, d.id, ($event.target as HTMLInputElement).checked)" /> {{ d.name }}</label>
            </fieldset>
          </template>

          <template v-if="r.action === 'message'">
            <label class="full">Message
              <textarea v-model="r.text" rows="3" required maxlength="1000" placeholder="FOG AHEAD&#10;SLOW DOWN"></textarea>
              <span class="hint">An empty line starts another page. Put in a value:
                <button v-for="i in w.inputs.filter((x) => !isNew(x.key))" :key="i.key" type="button" class="link chip" @click="insert(r, i.key)">{{ inputLabel(i) }}</button>
                <button type="button" class="link chip" @click="insert(r, 'level')">Name of the level</button>
              </span>
            </label>
          </template>
          <template v-if="r.action === 'message' || r.action === 'beacon'">
            <label>Lasts (min) <input :value="r.minutes" type="number" class="num" min="2" max="1440" placeholder="60" title="It is renewed while the level lasts, and ends by itself if this server stops" @change="((r.minutes = number(($event.target as HTMLInputElement).value)), (r.repeat = undefined))" /></label>
          </template>
          <label v-if="r.action === 'message'">Priority <input :value="r.priority" type="number" class="num" min="1" max="127" :placeholder="r.levels.some((k) => w.levels.find((l) => l.key === k)?.severity === 'warning') ? '90' : '80'" title="A message with a higher one replaces it. Messages that people write have 128." @change="r.priority = number(($event.target as HTMLInputElement).value)" /></label>
          <label v-if="r.action === 'message'" class="check"><input v-model="r.flash" type="checkbox" /> Flash the sign's own beacons</label>
          <template v-if="r.action === 'camera'">
            <label>Saved position <input v-model="r.preset" required maxlength="100" placeholder="Northbound" /></label>
            <label>Afterwards turn to <input v-model="r.endPreset" maxlength="100" placeholder="stay there" /></label>
          </template>
          <label v-if="r.action === 'snapshot'">Again every (min) <MinutesInput v-model="r.repeat" placeholder="once" /></label>
          <template v-if="r.action === 'command'">
            <label>Command <input v-model.trim="r.command" required size="14" placeholder="write" /></label>
            <label class="full">Parameters (JSON) <JsonInput v-model="r.params" :rows="3" /></label>
            <label class="full">Parameters that take it back when the level ends (JSON, may be empty) <JsonInput v-model="r.endParams" :rows="3" /></label>
          </template>
          <template v-if="r.action === 'email'">
            <label class="full">Addresses <input :value="r.emails?.join(', ')" required placeholder="operations@example.com" @change="r.emails = ($event.target as HTMLInputElement).value.split(/[\s,;]+/).filter(Boolean)" /></label>
            <label class="full">Subject <input v-model="r.subject" maxlength="200" placeholder="the system and the level" /></label>
            <label class="full">Text <textarea v-model="r.text" rows="3" maxlength="5000" placeholder="the level and all inputs"></textarea></label>
          </template>
          <label class="grow">Name in lists <input v-model="r.name" maxlength="100" placeholder="made from what it does" /></label>
        </div>
      </div>
      <button type="button" class="secondary small" @click="addResponse">Add a response</button>
    </section>
    <p v-for="p in problems" :key="p" class="error">{{ p }}</p>
  </div>
</template>

<style scoped>
.warning-editor .tabs { margin-bottom: 10px; }
.warning-editor section > .hint { margin: 0 0 10px; }
.step-head { gap: 10px; align-items: baseline; }
.step-head .hint { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.step-head .row { gap: 12px; }
.level-step { border-left: 5px solid var(--st-attention); }
.level-step.warning { border-left-color: var(--st-urgent); }
.group { margin: 10px 0; padding: 8px 10px; background: var(--soft); border-radius: 6px; }
.group-head { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-bottom: 8px; font-size: 14px; }
.group-head .link { margin-left: auto; }
.group .binding { font-size: 14px; }
.warning-editor .binding input { width: 130px; flex: 0 1 auto; }
.warning-editor .binding input.grow { flex: 1 1 260px; }
.warning-editor .binding input[type=text]:not(.grow) { flex: 1 1 130px; max-width: 420px; }
.warning-editor :deep(.num) { width: 90px !important; }
.picks { border: 1px solid var(--line); border-radius: 6px; padding: 4px 10px 8px; margin: 0; display: flex; flex-wrap: wrap; gap: 4px 14px; align-items: center; }
.picks legend { font-size: 13px; padding: 0 4px; }
details { margin-top: 10px; font-size: 14px; }
details .step-body { margin-top: 8px; }
summary { cursor: pointer; color: var(--text-3); }
code + code { margin-left: 6px; }
.chip { margin-right: 8px; }
.general { margin-top: 14px; }
textarea { font: inherit; padding: 6px 8px; border: 1px solid var(--line-strong); border-radius: 6px; }
</style>
