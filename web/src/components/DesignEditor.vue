<script setup lang="ts">
import { computed, watchEffect } from 'vue'
import type { StateRule, SystemDesign, SystemPart } from '../api'
import { LEVELS, OPENS } from '../systems'
import { newSpec } from '../warning'
import LabelsInput from './LabelsInput.vue'
import WarningEditor from './WarningEditor.vue'

// What a system is made of, what tells its state, and the limits people set.
const d = defineModel<SystemDesign>({ required: true })
defineProps<{ template?: boolean }>()

const slug = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+|_+$/g, '').slice(0, 30) || 'part'
function named(p: SystemPart) {
  // The key stays once something refers to it.
  if (p.key && !p.key.startsWith('new_')) return
  const old = p.key
  let key = slug(p.name)
  for (let n = 2; d.value.parts.some((x) => x !== p && x.key === key); n++) key = `${slug(p.name)}_${n}`
  p.key = key
  if (d.value.state) d.value.state.parts = d.value.state.parts.map((k) => (k === old ? key : k))
  for (const s of d.value.settings ?? []) if (s.part === old) s.part = key
  for (const x of [...(d.value.warning?.inputs ?? []), ...(d.value.warning?.responses ?? [])]) if (x.part === old) x.part = key
}
const addPart = () => d.value.parts.push({ key: `new_${d.value.parts.length + 1}_${Date.now() % 1000}`, name: '' })
function removePart(i: number) {
  const [p] = d.value.parts.splice(i, 1)
  if (d.value.state) d.value.state.parts = d.value.state.parts.filter((k) => k !== p!.key)
  d.value.settings = d.value.settings?.filter((s) => s.part !== p!.key)
}
const told = computed({
  get: () => !!d.value.state,
  set: (on) => (d.value.state = on ? { parts: d.value.parts[0] ? [d.value.parts[0].key] : [], stream: '', rules: [{ op: 'gte', value: 1, level: 'warning', label: 'Warning' }] } : undefined),
})
// A part that tells the state cannot follow it.
watchEffect(() => {
  for (const p of d.value.parts) if (p.follows && d.value.state?.parts.includes(p.key)) p.follows = undefined
})
const warns = computed({ get: () => !!d.value.warning, set: (on) => (d.value.warning = on ? newSpec(d.value.parts) : undefined) })
const OPS: Record<StateRule['op'], string> = { eq: 'is', ne: 'is not', gt: 'is above', gte: 'is at least', lt: 'is below', lte: 'is at most' }
const setValue = (r: StateRule, text: string) => (r.value = text.trim() !== '' && Number.isFinite(Number(text)) ? Number(text) : text === 'true' ? true : text === 'false' ? false : text)
const setStreams = (p: SystemPart, text: string) => (p.streams = text.split(/[\s,]+/).filter(Boolean))
const number = (v: string) => (v === '' ? undefined : Number(v))
const addSetting = () => (d.value.settings ??= []).push({ key: '', name: '', part: d.value.parts[0]?.key ?? '' })
</script>

<template>
  <label class="grow">What it is <input v-model="d.type" required maxlength="100" placeholder="High wind warning" /><span class="hint">The map can show only systems of one type.</span></label>
  <label v-if="template">Label of a site <input v-model="d.by" placeholder="site" /><span class="hint">Equipment of one site shares its value.</span></label>
  <label class="full">About <input v-model="d.about" maxlength="2000" placeholder="What it does" /></label>

  <h3 class="full">Parts</h3>
  <div v-for="(p, i) in d.parts" :key="i" class="step full">
    <div class="step-head"><strong>{{ p.name || 'New part' }}</strong><button v-if="d.parts.length > 1" type="button" class="link" @click="removePart(i)">Remove</button></div>
    <div class="step-body">
      <label>Name <input v-model="p.name" required maxlength="100" placeholder="Signs" @change="named(p)" /></label>
      <label class="grow">Labels of this equipment <LabelsInput v-model="p.labels" placeholder="kind=gust-sign" /></label>
      <label class="grow">Readings to show <input :value="p.streams?.join(', ')" placeholder="message, minutes_left" @change="setStreams(p, ($event.target as HTMLInputElement).value)" /></label>
      <label>A click opens <select v-model="p.open"><option v-for="(n, k) in OPENS" :key="k" :value="k || undefined">{{ n }}</option></select></label>
      <label v-if="!d.state?.parts.includes(p.key)" class="check"><input v-model="p.follows" type="checkbox" /> Assets of this part, such as a road, show the state of the system</label>
    </div>
  </div>
  <button type="button" class="secondary small" @click="addPart">Add a part</button>

  <h3 class="full">State</h3>
  <label class="check full"><input v-model="told" type="checkbox" /> A reading tells the state</label>
  <p v-if="!d.state" class="hint full">Without it, open alarms and quiet devices tell how the system is doing. They count either way.</p>
  <template v-else>
    <fieldset class="full"><legend>Of these parts, the worst counts</legend>
      <label v-for="p in d.parts" :key="p.key" class="check"><input v-model="d.state.parts" type="checkbox" :value="p.key" /> {{ p.name || 'New part' }}</label>
    </fieldset>
    <label class="grow">Reading <input v-model="d.state.stream" required placeholder="wind_state" /></label>
    <label>Too old after <input v-model="d.state.maxAge" size="6" placeholder="30m" pattern="\d+(m|h)" title="Like 15m or 24h" /></label>
    <div v-for="(r, i) in d.state.rules" :key="i" class="binding full">
      <span>When it</span>
      <select v-model="r.op" aria-label="Comparison"><option v-for="(n, k) in OPS" :key="k" :value="k">{{ n }}</option></select>
      <input :value="String(r.value)" required size="10" aria-label="Value" @change="setValue(r, ($event.target as HTMLInputElement).value)" />
      <span>say</span>
      <input v-model="r.label" required size="16" maxlength="60" placeholder="High wind" aria-label="What it says" />
      <select v-model="r.level" aria-label="Level"><option v-for="(n, k) in LEVELS" :key="k" :value="k">{{ n }}</option></select>
      <button v-if="d.state.rules.length > 1" type="button" class="link" @click="d.state.rules.splice(i, 1)">Remove</button>
    </div>
    <button type="button" class="secondary small" @click="d.state.rules.push({ op: 'eq', value: '', level: 'advisory', label: '' })">Add a rule</button>
    <p class="hint full">The first rule that fits counts. If none does, it is normal.</p>
  </template>

  <template v-if="template || d.warning">
    <h3 class="full">Warning</h3>
    <label class="check full"><input v-model="warns" type="checkbox" /> It works out a level of warning from readings, and acts on it</label>
    <p class="hint full">{{ d.warning ? 'Its level then tells the state. Each system can use this as it is, or have its own.' : 'For example ice, fog or high water, with messages on signs, beacons and cameras.' }} It is off until someone switches it on for a system.</p>
    <WarningEditor v-if="d.warning" v-model="d.warning" :parts="d.parts" template />
  </template>

  <h3 class="full">Limits people set</h3>
  <p class="hint full">A limit shows on the system's page and changes all devices of a part at once. Calculations and automations can read it as the attribute of that name, or the device takes it as a command.</p>
  <div v-for="(s, i) in d.settings ?? []" :key="i" class="step full">
    <div class="step-head"><strong>{{ s.name || 'New limit' }}</strong><button type="button" class="link" @click="d.settings!.splice(i, 1)">Remove</button></div>
    <div class="step-body">
      <label>Name <input v-model="s.name" required maxlength="100" placeholder="High wind from" /></label>
      <label>Attribute or field <input v-model="s.key" required size="12" placeholder="threshold" /></label>
      <label>Part <select v-model="s.part" required><option v-for="p in d.parts" :key="p.key" :value="p.key">{{ p.name || 'New part' }}</option></select></label>
      <label>Unit <input v-model="s.unit" size="6" maxlength="20" placeholder="km/h" /></label>
      <label>Least <input :value="s.min" type="number" step="any" class="num" @change="s.min = number(($event.target as HTMLInputElement).value)" /></label>
      <label>Most <input :value="s.max" type="number" step="any" class="num" @change="s.max = number(($event.target as HTMLInputElement).value)" /></label>
      <label>If not set <input :value="s.default" type="number" step="any" class="num" @change="s.default = number(($event.target as HTMLInputElement).value)" /></label>
      <label>Sent as a command to <input :value="s.stream" size="12" placeholder="kept here" @change="s.stream = ($event.target as HTMLInputElement).value.trim() || undefined" /></label>
      <label v-if="s.stream" class="grow">Attribute that shows it <input v-model="s.shown" placeholder="wind.settings.threshold" /></label>
    </div>
  </div>
  <button type="button" class="secondary small" @click="addSetting">Add a limit</button>
</template>
