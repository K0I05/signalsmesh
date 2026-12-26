<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type PlanAction, type PlanContact, type PlanSpec, type ResponsePlan, type Target } from '../api'
import { say } from '../dialogs'
import { KINDS, SEVERITIES, kindName } from '../incident'
import { clean } from '../processing'
import { current } from '../workspace'
import JsonInput from './JsonInput.vue'
import Modal from './Modal.vue'
import TargetPicker from './TargetPicker.vue'

// Writes a response plan: what to send, what to do and whom to call.
const props = defineProps<{ plan?: ResponsePlan }>()
const emit = defineEmits<{ close: []; saved: [] }>()

type Does = 'message' | 'pattern' | 'camera' | 'other'
const DOES: Record<Does, string> = { message: 'Message on signs', pattern: 'Timing pattern for signals', camera: 'Turn cameras to a preset', other: 'Another command' }
interface Row {
  title: string
  does: Does
  to?: Target
  text: string
  minutes: number
  pattern: string
  preset: string
  command: string
  params?: Record<string, unknown>
  undo?: Record<string, unknown>
  ttl?: string
  was?: PlanAction // keeps what the form has no field for
}
const row = (r: Partial<Row> = {}): Row => ({ title: '', does: 'message', text: '', minutes: 60, pattern: '{{attributes.incident_pattern}}', preset: '{{attributes.incident_preset}}', command: '', ...r })
const only = (o: Record<string, unknown> | undefined, keys: string[]) => Object.keys(o ?? {}).every((k) => keys.includes(k))
function read(a: PlanAction): Row {
  const p = a.params ?? {}
  const v = (typeof p.value === 'object' ? p.value : undefined) as Record<string, unknown> | undefined
  const base = { title: a.title, to: a.to, ttl: a.ttl, was: a }
  if (a.command === 'write' && p.stream === 'message' && (typeof p.value === 'string' || typeof v?.text === 'string'))
    return row({ ...base, does: 'message', text: String(v?.text ?? p.value), minutes: Number(v?.minutes ?? 60) })
  if (a.command === 'write' && p.stream === 'pattern' && v && only(v, ['pattern', 'minutes']) && !a.undo)
    return row({ ...base, does: 'pattern', pattern: String(v.pattern), minutes: Number(v.minutes ?? 60) })
  if (a.command === 'ptz' && only(p, ['preset'])) return row({ ...base, does: 'camera', preset: String(p.preset ?? '') })
  return row({ ...base, does: 'other', command: a.command, params: a.params, undo: a.undo })
}
function write(r: Row): PlanAction {
  const base = { title: r.title, to: r.to, ttl: r.ttl }
  // More than the text and time of a message, such as its priority, stays.
  const kept = r.does === 'message' && r.was?.params?.stream === 'message' && typeof r.was.params.value === 'object' ? (r.was.params.value as object) : {}
  if (r.does === 'message') return { ...base, command: 'write', params: { stream: 'message', value: { ...kept, text: r.text, minutes: r.minutes } } }
  if (r.does === 'pattern') return { ...base, command: 'write', params: { stream: 'pattern', value: { pattern: /^\d+$/.test(r.pattern.trim()) ? Number(r.pattern) : r.pattern, minutes: r.minutes } } }
  if (r.does === 'camera') return { ...base, command: 'ptz', params: { preset: r.preset } }
  return { ...base, command: r.command, params: r.params, undo: r.undo }
}

const spec = props.plan?.spec ?? {}
const form = ref({
  name: props.plan?.name ?? '',
  about: spec.about ?? '',
  kinds: [...(spec.kinds ?? [])],
  from: spec.from ?? 'minor',
  tasks: (spec.tasks ?? []).join('\n'),
})
const rows = ref<Row[]>((spec.actions ?? []).map(read))
const contacts = ref<PlanContact[]>((spec.contacts ?? []).map((c) => ({ ...c })))
const kinds = computed(() => [...KINDS, ...(spec.kinds ?? []).filter((k) => !KINDS.some(([x]) => x === k)).map((k): [string, string] => [k, kindName(k)])])

const LIKELY: Record<Does, string> = { message: 'message-sign', pattern: 'traffic-signal', camera: 'camera', other: '' }
const target = (d: Does): Target => ({ label: 'corridor', kind: 'device', labels: LIKELY[d] ? { kind: LIKELY[d] } : undefined })
const TITLE: Record<Does, string> = { message: 'Warn drivers', pattern: 'Incident timing', camera: 'Turn the camera', other: '' }
const add = (d: Does) => rows.value.push(row({ does: d, title: TITLE[d], to: target(d) }))

const error = ref('')
const busy = ref(false)
async function save() {
  error.value = ''
  busy.value = true
  const f = form.value
  const out: PlanSpec = clean({
    about: f.about.trim() || undefined, kinds: f.kinds, from: f.from === 'minor' ? undefined : f.from, actions: rows.value.map(write),
    tasks: f.tasks.split('\n').map((t) => t.trim()).filter(Boolean), contacts: contacts.value,
  })
  try {
    await api.savePlan(current.value, { id: props.plan?.id, name: f.name, spec: out, enabled: props.plan?.enabled ?? true })
    say(`Saved ${f.name}`)
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal :title="plan ? plan.name : 'New response plan'" wide v-model:error="error" @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <label class="wide">Name <input v-model="form.name" required maxlength="200" placeholder="Crash" /></label>
      <label>Suggested from <select v-model="form.from"><option v-for="[k, t] in SEVERITIES" :key="k" :value="k">{{ t }}</option></select></label>
      <label class="full">What it does <input v-model="form.about" maxlength="2000" placeholder="Warns drivers and turns the cameras" /></label>
      <fieldset class="full">
        <legend>Suggested for {{ form.kinds.length ? '' : '(none picked: any kind)' }}</legend>
        <label v-for="[k, t] in kinds" :key="k" class="check"><input v-model="form.kinds" type="checkbox" :value="k" /> {{ t }}</label>
      </fieldset>

      <h3 class="full">Send to devices</h3>
      <div v-for="(r, n) in rows" :key="n" class="step full">
        <div class="step-head"><strong>{{ DOES[r.does] }}</strong><button type="button" class="link" @click="rows.splice(n, 1)">Remove</button></div>
        <div class="step-body">
          <label class="wide">Title <input v-model="r.title" required maxlength="200" /></label>
          <label class="full">To the devices around the incident <TargetPicker v-model="r.to" self="Choose" kind="device" required /></label>
          <template v-if="r.does === 'message'">
            <label class="full">Message <textarea v-model="r.text" rows="3" required maxlength="1000" placeholder="CRASH AHEAD&#10;{{incident.lanes}}"></textarea></label>
            <label>Minutes <input v-model.number="r.minutes" type="number" min="1" max="65534" required /></label>
          </template>
          <template v-else-if="r.does === 'pattern'">
            <label class="wide">Pattern <input v-model="r.pattern" required /></label>
            <label>Minutes <input v-model.number="r.minutes" type="number" min="1" max="1440" required /></label>
          </template>
          <label v-else-if="r.does === 'camera'" class="wide">Preset <input v-model="r.preset" required /></label>
          <template v-else>
            <label>Command <input v-model="r.command" required placeholder="write" /></label>
            <label class="full">Parameters (JSON) <JsonInput v-model="r.params" :rows="3" /></label>
            <label class="full">Parameters that take it back (JSON) <JsonInput v-model="r.undo" :rows="2" placeholder="Empty: it is not taken back" /></label>
          </template>
        </div>
      </div>
      <div class="full actions"><button v-for="(t, d) in DOES" :key="d" type="button" class="small" @click="add(d)">+ {{ t }}</button></div>
      <p class="hint full" v-pre>
        Texts may have values in them: {{incident.lanes}}, {{incident.location}}, {{incident.title}}, {{labels.corridor}} and {{attributes.incident_pattern}}, a server
        attribute of the device. A device without that value is left out, and the person who uses the plan sees why.
      </p>

      <h3 class="full">Tasks</h3>
      <label class="full">One on each line <textarea v-model="form.tasks" rows="4" placeholder="Confirm it on the cameras"></textarea></label>

      <h3 class="full">People to call</h3>
      <div v-for="(c, n) in contacts" :key="n" class="full plan-contact">
        <input v-model="c.name" required maxlength="200" placeholder="Police dispatch" aria-label="Name" />
        <input v-model="c.role" maxlength="200" placeholder="Highway patrol" aria-label="Role" />
        <input v-model="c.phone" type="tel" maxlength="50" placeholder="Phone" aria-label="Phone" />
        <input v-model="c.email" type="email" placeholder="Email" aria-label="Email" />
        <button type="button" class="link" @click="contacts.splice(n, 1)">Remove</button>
      </div>
      <div class="full actions"><button type="button" class="small" @click="contacts.push({ name: '' })">+ Person</button></div>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="busy">Save plan</button>
      </div>
    </form>
  </Modal>
</template>
