<script setup lang="ts">
import { ref, watch } from 'vue'
import { IN_FILE, get, set, type Field, type Spec } from '../edge'

// One setting of a device that an edge node reads. bare leaves out the label,
// for a table that has it above.
const props = defineProps<{ field: Field; spec: Spec; bare?: boolean; placeholder?: string }>()
const f = props.field
const asText = ['numbers', 'range', 'curve', 'pairs'].includes(f.kind ?? '')

const show = (v: any): string =>
  v === undefined || v === null ? ''
  : f.kind === 'curve' ? v.map((l: number[]) => l.join(', ')).join('\n')
  : f.kind === 'pairs' ? Object.entries(v).map(([k, x]) => `${k}: ${x}`).join('\n')
  : Array.isArray(v) ? v.join(', ') : String(v)
const split = (s: string) => s.split(/[\s,;]+/).filter(Boolean).map(Number)
function read(s: string): unknown {
  if (!s.trim()) return undefined
  if (f.kind === 'pairs') {
    const out: Record<string, string> = {}
    for (const line of s.split('\n').filter((l) => l.trim())) {
      const at = line.indexOf(':')
      if (at < 1) throw new Error('Write one on each line, like Name: value')
      out[line.slice(0, at).trim()] = line.slice(at + 1).trim()
    }
    return out
  }
  const list = f.kind === 'curve' ? s.split('\n').filter((l) => l.trim()).map(split) : split(s)
  if (list.flat().some(isNaN)) throw new Error('Only numbers, with commas between them')
  if (f.kind === 'range' && list.length !== 2) throw new Error('Give two numbers, like 0, 120')
  if (f.kind === 'curve' && list.some((l) => (l as number[]).length !== 2)) throw new Error('Give two numbers on each line')
  return list
}

// Lists are typed as text, so what is being typed stays as it is.
const text = ref(show(get(props.spec, f.key)))
let last = JSON.stringify(get(props.spec, f.key))
watch(() => JSON.stringify(get(props.spec, f.key)), (v) => {
  if (v !== last) text.value = show(get(props.spec, f.key))
  last = v
})
function put(e: Event) {
  const el = e.target as HTMLInputElement | HTMLTextAreaElement
  if (!asText) {
    set(props.spec, f.key, f.kind === 'number' ? (el.value === '' ? undefined : Number(el.value)) : el.value)
    return
  }
  text.value = el.value
  try {
    const v = read(el.value)
    last = JSON.stringify(v)
    set(props.spec, f.key, v)
    el.setCustomValidity('')
  } catch (err) {
    el.setCustomValidity((err as Error).message)
  }
}
const tick = (e: Event) => {
  const on = (e.target as HTMLInputElement).checked
  set(props.spec, f.key, f.on ? (on ? undefined : false) : on || undefined)
}
const DURATION = '(\\d+(\\.\\d+)?(ms|s|m|h))+'
const value = () => show(get(props.spec, f.key))
</script>

<template>
  <label :class="{ check: field.kind === 'check', full: !bare && (field.kind === 'check' || field.kind === 'curve' || field.kind === 'pairs' || field.kind === 'long'), bare }">
    <template v-if="field.kind === 'check'">
      <input type="checkbox" :checked="field.on ? get(spec, field.key) !== false : !!get(spec, field.key)" :aria-label="field.label" @change="tick" />
      <span v-if="!bare">{{ field.label }}<span v-if="field.hint" class="hint sub">{{ field.hint }}</span></span>
    </template>
    <template v-else>
      <span v-if="!bare">{{ field.label }}</span>
      <select v-if="field.kind === 'select'" :value="value()" :required="field.need" :aria-label="field.label" @change="put">
        <option v-if="get(spec, field.key) && !(get(spec, field.key) in field.options!)" :value="get(spec, field.key)">{{ get(spec, field.key) }}</option>
        <option v-for="(l, k) in field.options" :key="k" :value="k">{{ l }}</option>
      </select>
      <textarea v-else-if="field.kind === 'curve' || field.kind === 'pairs' || field.kind === 'long'" :value="asText ? text : value()" rows="3" :placeholder="placeholder ?? field.placeholder" spellcheck="false" :aria-label="field.label" @input="put"></textarea>
      <input
        v-else :value="asText ? text : value()" :required="field.need" :placeholder="placeholder ?? field.placeholder" :aria-label="field.label" spellcheck="false" autocapitalize="off"
        :type="field.kind === 'number' ? 'number' : field.kind === 'secret' && !value().startsWith('$') ? 'password' : 'text'" step="any"
        :autocomplete="field.kind === 'secret' ? 'new-password' : 'off'"
        :pattern="field.kind === 'time' ? DURATION : undefined" :title="field.kind === 'time' ? 'A time such as 500ms, 10s, 5m or 1h' : undefined"
        @input="put" @focus="field.kind === 'secret' && ($event.target as HTMLInputElement).select()"
      />
      <span v-if="field.kind === 'secret' && value() === IN_FILE" class="hint">Stays in the file on the edge computer. Type over it to use another.</span>
      <span v-else-if="field.hint && !bare" class="hint">{{ field.hint }}</span>
    </template>
  </label>
</template>
