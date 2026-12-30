<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Relation, type RelationKind, type Thing } from '../api'
import { KINDS, MEDIA, verb } from '../relations'
import { say } from '../dialogs'
import Modal from './Modal.vue'
import ThingPicker from './ThingPicker.vue'

// Adds a relationship, or changes when one holds. With one given, the new
// relationship is about that thing.
const props = defineProps<{ things: Thing[]; relation?: Relation; one?: string }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const error = ref('')
const busy = ref(false)
const local = (iso?: string) => {
  if (!iso) return ''
  const d = new Date(iso)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}
const r = props.relation
const form = ref({
  from: r?.from ?? props.one ?? '', to: r?.to ?? '', kind: (r?.kind ?? 'feeds') as RelationKind, medium: r?.medium ?? '',
  starts: r ? local(r.startsAt) : '', ends: local(r?.endsAt), note: r?.note ?? '',
})
const dates = ref(!!r)
const nameOf = (id: string) => props.things.find((t) => t.id === id)?.name
const reads = computed(() => {
  const [a, b] = [nameOf(form.value.from), nameOf(form.value.to)]
  return a && b ? `${a} ${verb({ kind: form.value.kind, medium: form.value.kind === 'feeds' ? form.value.medium : '' })} ${b}.` : ''
})
const swap = () => ([form.value.from, form.value.to] = [form.value.to, form.value.from])
const iso = (v: string) => (v ? new Date(v).toISOString() : '')

async function save(more = false) {
  error.value = ''
  busy.value = true
  const f = form.value
  const medium = f.kind === 'feeds' ? f.medium : ''
  try {
    if (r) await api.updateRelation(r.id, { medium, startsAt: f.starts === local(r.startsAt) ? undefined : iso(f.starts), endsAt: f.ends === local(r.endsAt) ? undefined : iso(f.ends), note: r.from && r.to ? f.note : undefined })
    else await api.addRelation({ from: f.from, to: f.to, kind: f.kind, medium, startsAt: iso(f.starts) || undefined, endsAt: iso(f.ends) || undefined, note: f.note || undefined })
    say(r ? 'Changes saved' : reads.value || 'Added')
    emit('saved')
    if (more) form.value = { ...f, from: props.one && f.from !== props.one ? '' : f.from, to: props.one && f.to === props.one ? f.to : '', note: '' }
    else emit('close')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal help="relationships#five-kinds" :title="relation ? 'Change a relationship' : 'Add a relationship'" v-model:error="error" @close="emit('close')">
    <form class="form" @submit.prevent="save()">
      <template v-if="!relation">
        <label class="full">This <ThingPicker v-model="form.from" :things="things" required /></label>
        <label class="full">
          <span>does what</span>
          <span class="rel-kinds">
            <label v-for="k in KINDS" :key="k.id" class="check"><input v-model="form.kind" type="radio" name="kind" :value="k.id" /> <span><b>{{ k.id }}</b> <small>{{ k.hint }}</small></span></label>
          </span>
        </label>
        <label class="full">to that <ThingPicker v-model="form.to" :things="things" required /></label>
        <button type="button" class="link" @click="swap">Swap the two</button>
      </template>
      <label v-if="form.kind === 'feeds'" class="full">What flows
        <select v-model="form.medium"><option value="">Not said</option><option v-for="m in MEDIA" :key="m">{{ m }}</option></select>
        <span class="hint">If another source gives the same, trouble counts as partial.</span>
      </label>
      <p v-if="reads" class="full rel-reads">{{ reads }}</p>
      <button v-if="!dates" type="button" class="link full" @click="dates = true">Only for some time, or with a note</button>
      <template v-else>
        <label>From <input v-model="form.starts" type="datetime-local" :required="!!relation" /></label>
        <label>Until <input v-model="form.ends" type="datetime-local" /></label>
        <label v-if="!relation || (relation.from && relation.to)" class="full">Note <input v-model="form.note" maxlength="500" placeholder="Breaker 14" /></label>
      </template>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button v-if="!relation" type="button" class="secondary" :disabled="busy || !form.from || !form.to" @click="save(true)">Add and go on</button>
        <button type="submit" :disabled="busy">{{ relation ? 'Save' : 'Add' }}</button>
      </div>
    </form>
  </Modal>
</template>
