<script setup lang="ts">
import { ref, watch } from 'vue'
import type { QualityLimits, QualityRule, QualitySpec } from '../api'

// The limits and rules of quality checks. What has no field here, such as
// jumps and usual values by month, stays as it is and is edited as JSON.
const spec = defineModel<QualitySpec>({ required: true })

type Row = { stream: string; min?: number | ''; max?: number | ''; stuck: string; near?: number | ''; rest: QualityLimits }
type Rule = { rule: QualityRule }
const rows = ref<Row[]>([])
const rules = ref<Rule[]>([])
const copy = <T,>(v: T) => JSON.parse(JSON.stringify(v)) as T
const num = (v?: number | '') => (typeof v === 'number' ? v : undefined)
function streams() {
  const out: QualitySpec['streams'] = {}
  for (const r of copy(rows.value)) {
    if (!r.stream) continue
    const { min: _min, max: _max, stuck, near: _near, ...rest } = r.rest
    out[r.stream] = copy({ ...rest, min: num(r.min), max: num(r.max), near: num(r.near), stuck: r.stuck.trim() ? { ...stuck, for: r.stuck.trim() } : undefined })
  }
  return out
}
const agree = () => copy(rules.value.map((r) => r.rule))
const sorted = (v: unknown) => JSON.stringify(v, (_, x) => (x && typeof x === 'object' && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1))) : x))
watch(
  spec,
  (s) => {
    if (sorted(streams()) !== sorted(s.streams ?? {}))
      rows.value = Object.entries(s.streams ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([stream, l]) => ({ stream, min: l.min, max: l.max, stuck: l.stuck?.for ?? '', near: l.near, rest: copy(l) }))
    if (sorted(agree()) !== sorted(s.agree ?? [])) rules.value = copy(s.agree ?? []).map((rule) => ({ rule: { ...rule, mark: rule.mark ?? 'suspect' } }))
  },
  { immediate: true, deep: true },
)
if (!rows.value.length) rows.value = [{ stream: '', stuck: '', rest: {} }]
watch([rows, rules], () => {
  spec.value.streams = streams()
  spec.value.agree = rules.value.length ? agree() : undefined
}, { deep: true })
const others = (l: QualityLimits) => [l.jump?.length && 'jumps', l.usual?.length && 'usual values by month', l.stuck?.except && 'exceptions', l.off && 'switched off'].filter(Boolean).join(', ')
const renamed = (r: QualityRule) => Object.entries(r.inputs ?? {}).filter(([k, v]) => k !== v)
function setNear(on: boolean) {
  spec.value.near = on ? { km: 30, atLeast: 2 } : undefined
}
</script>

<template>
  <div class="full">
    <div class="field">Limits</div>
    <div class="quality-limits">
      <table>
        <thead><tr><th>Stream</th><th>Lowest possible</th><th>Highest possible</th><th>Must move within</th><th>From neighbours at most</th><th></th></tr></thead>
        <tbody>
          <tr v-for="(r, i) in rows" :key="i">
            <td><input v-model.trim="r.stream" required placeholder="temperature" aria-label="Stream" /><div v-if="others(r.rest)" class="hint">also {{ others(r.rest) }}</div></td>
            <td><input v-model.number="r.min" type="number" step="any" aria-label="Lowest possible" /></td>
            <td><input v-model.number="r.max" type="number" step="any" aria-label="Highest possible" /></td>
            <td><input v-model="r.stuck" size="6" placeholder="6h" pattern="\s*([0-9.]+(h|m|s))*\s*" title="A time such as 6h or 90m" aria-label="Must move within" /></td>
            <td><input v-model.number="r.near" type="number" step="any" min="0" :disabled="!spec.near" aria-label="From neighbours at most" /></td>
            <td><button type="button" class="link" @click="rows.splice(i, 1)">Remove</button></td>
          </tr>
        </tbody>
      </table>
    </div>
    <button type="button" class="secondary small" @click="rows.push({ stream: '', stuck: '', rest: {} })">Add a stream</button>
  </div>
  <p class="hint full">
    A value outside what is possible is <strong>bad</strong>: it starts no alarm and counts in no result. The other checks make a reading
    <strong>suspect</strong>: it counts, with a mark. One <code>*</code> stands for any number, as in <code>pavement*.surface_temperature</code>.
    How fast a value may change and what is usual in each month can be set with “Edit as JSON”.
  </p>
  <div class="full">
    <div class="field">Readings that must agree</div>
    <div v-for="(r, i) in rules" :key="i" class="binding">
      <input v-model="r.rule.ok" class="code grow" required placeholder="dewpoint <= temperature + 0.5" aria-label="What must be true" />
      else
      <select v-model="r.rule.mark" aria-label="Mark"><option value="suspect">suspect</option><option value="bad">bad</option></select>:
      <input v-model="r.rule.name" class="grow" required placeholder="Dew point is above the air temperature" aria-label="What is wrong then" />
      <button type="button" class="link" @click="rules.splice(i, 1)">Remove</button>
      <div v-if="renamed(r.rule).length" class="hint full">with {{ renamed(r.rule).map(([k, v]) => `${k} = ${v}`).join(', ') }}</div>
    </div>
    <button type="button" class="secondary small" @click="rules.push({ rule: { name: '', ok: '', mark: 'suspect' } })">Add a rule</button>
  </div>
  <label class="check full"><input type="checkbox" :checked="!!spec.near" @change="setNear(($event.target as HTMLInputElement).checked)" /> Compare devices with the ones around them</label>
  <template v-if="spec.near">
    <label>Within (km) <input v-model.number="spec.near.km" type="number" min="0.1" step="any" required /></label>
    <label>Height differs by at most (m) <input v-model.number="spec.near.height" type="number" min="0" step="any" placeholder="any" /></label>
    <label>Neighbours needed <input v-model.number="spec.near.atLeast" type="number" min="2" placeholder="2" /></label>
  </template>
</template>

<style scoped>
.quality-limits { overflow-x: auto; margin-bottom: 8px; }
.quality-limits th { font-weight: 500; font-size: 13px; color: var(--muted); }
.quality-limits th, .quality-limits td { padding: 3px 8px 3px 0; border: 0; }
.quality-limits td { vertical-align: top; }
.quality-limits input { width: 100%; min-width: 80px; box-sizing: border-box; padding: 4px 6px; }
.quality-limits td:first-child input { min-width: 210px; }
</style>
