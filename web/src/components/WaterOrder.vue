<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Field } from '../api'
import { say } from '../dialogs'
import { long, mm, needs } from '../farm'
import { dayTime, stop } from '../road'
import Modal from './Modal.vue'

// Orders water for one field, or for several that need it. A person decides
// here; the server only carries it out.
const props = defineProps<{ fields: Field[] }>()
const emit = defineEmits<{ close: []; ordered: [] }>()

const local = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16)
// The evening loses the least to the sun and the wind.
const evening = new Date()
evening.setHours(21, 0, 0, 0)
const start = ref(local(evening.getTime() > Date.now() ? evening : new Date()))
const now = ref(false)

const rows = ref(props.fields.map((f) => {
  const w = f.setup!.water!
  const most = Math.floor((w.rate! * (w.most ?? 720)) / 6) / 10
  return { f, w, most, on: true, give: Math.min(most, f.water?.give || Math.round((f.water?.short ?? 0) / ((w.use ?? 75) / 100) * 10) / 10 || 5), problem: '', done: false }
}))
const minutes = (r: (typeof rows.value)[number]) => (r.give / r.w.rate!) * 60
const startsAt = computed(() => (now.value ? new Date() : new Date(start.value)))
// Fields on one pump follow each other, in this order.
const plan = computed(() => {
  const free: Record<string, number> = {}
  return rows.value.map((r) => {
    const pump = r.w.pump || `valve ${r.w.valve}`
    const from = Math.max(startsAt.value.getTime(), free[pump] ?? 0)
    const to = from + minutes(r) * 60000
    if (r.on) free[pump] = to
    return { from, to }
  })
})
const error = ref('')
const busy = ref(false)
async function send() {
  busy.value = true
  error.value = ''
  for (const r of rows.value) {
    if (!r.on || r.done) continue
    try {
      await api.orderWatering(r.f.id, { startsAt: now.value ? undefined : startsAt.value.toISOString(), minutes: Math.round(minutes(r) * 10) / 10 })
      r.done = true
      r.problem = ''
    } catch (e) {
      r.problem = (e as Error).message
    }
  }
  busy.value = false
  const failed = rows.value.filter((r) => r.problem)
  if (failed.length) {
    error.value = failed.map((r) => (rows.value.length > 1 ? `${r.f.name}: ${r.problem}` : r.problem)).join(' ')
    return
  }
  say(now.value ? 'Ordered. The valve gets it within seconds.' : 'Ordered. The water comes on by itself.')
  emit('ordered')
}
const one = computed(() => (props.fields.length === 1 && props.fields[0]!.water ? needs(props.fields[0]!.water, props.fields[0]!.setup!.water!) : undefined))
</script>

<template>
  <Modal v-model:error="error" :title="fields.length === 1 ? `Water ${fields[0]!.name}` : 'Water the fields that need it'" :wide="fields.length > 1" help="irrigation#order-water" @close="emit('close')">
    <form class="form" @submit.prevent="send">
      <p v-if="one" class="full">{{ one.text }}</p>
      <label>Start <input v-model="start" type="datetime-local" :disabled="now" required /></label>
      <label class="check"><input v-model="now" type="checkbox" /> Now</label>
      <template v-if="fields.length === 1">
        <label>Water (mm) <input v-model.number="rows[0]!.give" type="number" min="0.1" :max="rows[0]!.most" step="any" required /></label>
        <p class="hint full">At {{ rows[0]!.w.rate }} mm/h that takes {{ long(minutes(rows[0]!)) }}, until {{ stop(dayTime(plan[0]!.to)) }} The valve may stay open for {{ long(rows[0]!.w.most ?? 720) }} at most.{{ rows[0]!.w.pump ? ' If another field uses the pump then, this one waits for its turn.' : '' }}</p>
      </template>
      <table v-else class="full">
        <thead><tr><th>Field</th><th class="n">Water (mm)</th><th class="n">Takes</th><th>About</th></tr></thead>
        <tbody><tr v-for="(r, i) in rows" :key="r.f.id">
          <td><label class="check"><input v-model="r.on" type="checkbox" :disabled="r.done" /> {{ r.f.name }}</label></td>
          <td class="n"><input v-model.number="r.give" type="number" min="0.1" :max="r.most" step="any" :required="r.on" :disabled="r.done || !r.on" :aria-label="`Water for ${r.f.name} in mm`" /></td>
          <td class="n">{{ long(minutes(r)) }}</td><td>{{ r.done ? 'Ordered' : r.on ? `${dayTime(plan[i]!.from)}` : '' }}</td></tr></tbody>
      </table>
      <p class="hint full">Each valve gets the time to stay open together with the order, so it closes by itself even if the connection is lost. An order is dropped if enough rain falls before it starts.</p>
      <div class="full"><button type="submit" :disabled="busy || !rows.some((r) => r.on && !r.done)">Order {{ fields.length === 1 && rows[0]!.give ? mm(rows[0]!.give) : 'the water' }}</button> <button type="button" class="secondary" @click="emit('close')">Cancel</button></div>
    </form>
  </Modal>
</template>
