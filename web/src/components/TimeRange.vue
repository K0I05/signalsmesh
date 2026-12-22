<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { CALENDAR, ROLLING, fixedRange, fmtTime, isFixed, parseLocal, resolveRange, toLocal } from '../widgets/timerange'

// The time range picker of a dashboard. The value is a range name (24h,
// this-week) or two Unix times for fixed dates.
const range = defineModel<string>({ required: true })
const props = defineProps<{ timezone: string }>()

const open = ref(false)
const from = ref('')
const to = ref('')
const problem = ref('')
const extra = computed(() => (!isFixed(range.value) && !(range.value in CALENDAR) && !ROLLING.includes(range.value) ? range.value : ''))
const label = computed(() => {
  if (!isFixed(range.value)) return ''
  const w = resolveRange(range.value, props.timezone)
  const o: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }
  return `${fmtTime(w.from, props.timezone, o)} – ${fmtTime(w.to, props.timezone, o)}`
})
const choice = computed({
  get: () => (open.value || isFixed(range.value) ? 'custom' : range.value),
  set: (v: string) => {
    open.value = v === 'custom'
    if (v !== 'custom') range.value = v
  },
})
watch(
  [open, () => range.value, () => props.timezone],
  () => {
    const w = resolveRange(range.value, props.timezone)
    from.value = toLocal(w.from, props.timezone)
    to.value = toLocal(w.to, props.timezone)
    problem.value = ''
  },
  { immediate: true },
)
function apply() {
  const a = parseLocal(from.value, props.timezone)
  const b = parseLocal(to.value, props.timezone)
  if (Number.isNaN(a) || Number.isNaN(b)) problem.value = 'Fill in both dates.'
  else if (a >= b) problem.value = 'The start must be before the end.'
  else {
    range.value = fixedRange(a, b)
    open.value = false
  }
}
</script>

<template>
  <span class="timerange">
    <select v-model="choice" aria-label="Time range">
      <option v-if="extra" :value="extra">Last {{ extra }}</option>
      <option v-for="r in ROLLING" :key="r" :value="r">Last {{ r }}</option>
      <option v-for="(name, r) in CALENDAR" :key="r" :value="r">{{ name }}</option>
      <option value="custom">Dates…</option>
    </select>
    <button v-if="isFixed(range) && !open" class="link" @click="open = true">{{ label }}</button>
    <form v-if="open" class="card timerange-form" @submit.prevent="apply">
      <label>From <input v-model="from" type="datetime-local" required /></label>
      <label>To <input v-model="to" type="datetime-local" required /></label>
      <span class="hint">Times in {{ timezone }}</span>
      <span v-if="problem" class="error">{{ problem }}</span>
      <div class="row"><button class="small">Show</button> <button type="button" class="link" @click="open = false">Cancel</button></div>
    </form>
  </span>
</template>
