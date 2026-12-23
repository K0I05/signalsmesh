<script setup lang="ts">
import { ref, watch } from 'vue'
import type { CalcInput } from '../api'
import TargetPicker from './TargetPicker.vue'

// Edits the named values expressions can use, kept as a map in the spec.
const model = defineModel<Record<string, CalcInput> | undefined>()
type Row = { name: string; input: CalcInput }
const toMap = (rows: Row[]) => {
  const out = Object.fromEntries(rows.filter((r) => r.name).map((r) => [r.name, r.input]))
  return Object.keys(out).length ? out : undefined
}
const rows = ref<Row[]>([])
watch(
  model,
  (m) => {
    if (JSON.stringify(toMap(rows.value) ?? {}) !== JSON.stringify(m ?? {}))
      rows.value = Object.entries(m ?? {}).map(([name, input]) => ({ name, input: JSON.parse(JSON.stringify(input)) }))
  },
  { immediate: true, deep: true },
)
watch(rows, (r) => (model.value = toMap(JSON.parse(JSON.stringify(r)))), { deep: true })

const kind = (i: CalcInput) => (i.attribute !== undefined ? 'attribute' : i.window !== undefined ? 'window' : 'stream')
function setKind(r: Row, k: string) {
  const name = r.input.stream ?? r.input.attribute ?? ''
  r.input = { from: r.input.from, ...(k === 'attribute' ? { attribute: name } : { stream: name }), ...(k === 'window' ? { window: '1h' } : {}) }
}
function setDefault(r: Row, text: string) {
  r.input.default = text === '' ? undefined : text === 'true' || text === 'false' ? text === 'true' : Number.isNaN(Number(text)) ? text : Number(text)
}
</script>

<template>
  <div class="full">
    <div v-for="(r, i) in rows" :key="i" class="binding">
      <input v-model.trim="r.name" required size="10" placeholder="limit" aria-label="Name used in expressions" /> =
      <select :value="kind(r.input)" aria-label="What it reads" @change="setKind(r, ($event.target as HTMLSelectElement).value)">
        <option value="stream">value of stream</option>
        <option value="window">recent values of stream</option>
        <option value="attribute">attribute</option>
      </select>
      <input v-if="kind(r.input) === 'attribute'" v-model.trim="r.input.attribute" required size="12" aria-label="Attribute" />
      <input v-else v-model.trim="r.input.stream" required size="12" aria-label="Stream" />
      <template v-if="kind(r.input) === 'window'">over <input v-model="r.input.window" required size="5" aria-label="How far back" /></template>
      of <TargetPicker v-model="r.input.from" self="itself" />
      <input
        :value="r.input.default ?? ''"
        size="8"
        placeholder="if missing"
        aria-label="Value to use when missing"
        @change="setDefault(r, ($event.target as HTMLInputElement).value)"
      />
      <button type="button" class="link" @click="rows.splice(i, 1)">Remove</button>
    </div>
    <button type="button" class="secondary small" @click="rows.push({ name: '', input: { attribute: '' } })">Add an input</button>
  </div>
</template>
