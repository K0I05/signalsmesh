<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api'
import { say } from '../dialogs'
import Modal from './Modal.vue'

// Adds the relationships of a table, after a look at what it would do.
const props = defineProps<{ workspace: string }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const error = ref('')
const csv = ref('')
const seen = ref<Awaited<ReturnType<typeof api.importRelations>>>()
async function run(dry: boolean) {
  error.value = ''
  try {
    const r = await api.importRelations(props.workspace, csv.value, dry)
    seen.value = r
    if (dry || r.problems.length) return
    say(`${r.added} relationships added`)
    emit('saved')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function file(e: Event) {
  const f = (e.target as HTMLInputElement).files?.[0]
  if (!f) return
  csv.value = await f.text()
  await run(true)
}
</script>

<template>
  <Modal help="relationships#say-how-things-hang-together" title="Import relationships" v-model:error="error" @close="emit('close')">
    <form class="form" @submit.prevent="run(!seen || !!seen.problems.length)">
      <p class="hint full">A CSV table with the columns <code>from, kind, to</code>, and if you like <code>medium, starts, ends, note</code>. Things are found by their name in this workspace and those inside it. Export gives such a table.</p>
      <label class="full">File <input type="file" accept=".csv,text/csv" @change="file" /></label>
      <label class="full">or paste it <textarea v-model="csv" rows="7" spellcheck="false" placeholder="from,kind,to,medium&#10;Brine pump,feeds,Ice pad,cooling&#10;Ice sensor,measures,Ice pad" @input="seen = undefined"></textarea></label>
      <template v-if="seen">
        <ul v-if="seen.problems.length" class="full rel-problems"><li v-for="(p, i) in seen.problems" :key="i"><b>Line {{ p.line }}:</b> {{ p.text }}</li></ul>
        <p v-else class="full">{{ seen.added }} would be added<template v-if="seen.same">, {{ seen.same }} are there already</template>.</p>
      </template>
      <div class="modal-foot">
        <button type="button" class="secondary" @click="emit('close')">Cancel</button>
        <button type="submit" :disabled="!csv.trim() || (seen && !seen.problems.length && !seen.added)">{{ seen && !seen.problems.length ? 'Import' : 'Check it' }}</button>
      </div>
    </form>
  </Modal>
</template>
