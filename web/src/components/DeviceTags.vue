<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type DeviceControl, type Tag } from '../api'
import { ask, say } from '../dialogs'
import { when } from '../composables'
import { ago } from '../widgets/format'
import Modal from './Modal.vue'

// The tags on a device, for all to see, and a way to add or remove one.
const props = defineProps<{ device: string; name: string; control?: DeviceControl }>()
const emit = defineEmits<{ changed: [] }>()
const tags = computed(() => props.control?.tags ?? [])
const adding = ref(false)
const form = ref<{ kind: Tag['kind']; note: string }>({ kind: 'stop', note: '' })
const error = ref('')

async function add() {
  try {
    const { cancelled } = await api.addTag(props.device, form.value)
    say(cancelled ? `Tag added, ${cancelled} waiting ${cancelled === 1 ? 'command' : 'commands'} cancelled` : 'Tag added')
    adding.value = false
    form.value = { kind: 'stop', note: '' }
    emit('changed')
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function remove(t: Tag) {
  const note = await ask('Take this tag off?', {
    label: 'Note for the operator log',
    text: `${t.kind === 'stop' ? 'Do not operate' : 'Caution'}: ${t.note} (${t.setBy}).${t.kind === 'stop' ? ' Commands to the device work again. Nothing is sent by itself because of this.' : ''}`,
    action: 'Take it off',
    optional: true,
  })
  if (note === null) return
  try {
    await api.removeTag(t.id, note)
    say('Tag taken off')
  } catch (e) {
    say((e as Error).message)
  }
  emit('changed')
}
</script>

<template>
  <div v-if="tags.length || control?.canCommand" class="device-tags">
    <p v-for="t in tags" :key="t.id" :class="t.kind === 'stop' ? 'w-stop' : 'w-caution'">
      <b>{{ t.kind === 'stop' ? 'Do not operate' : 'Caution' }}</b> {{ t.note }}
      <small :title="when(t.setAt)">{{ t.setBy }}, {{ ago(t.setAt) }}</small>
      <button v-if="t.canRemove" type="button" class="link" @click="remove(t)">Take off</button>
    </p>
    <button v-if="control?.canCommand" type="button" class="link small" @click="adding = true">Add a tag</button>
    <Modal v-if="adding" v-model:error="error" :title="`Tag ${name}`" @close="adding = false">
      <form class="form" @submit.prevent="add">
        <label class="full check"><input v-model="form.kind" type="radio" value="stop" /> <span><b>Do not operate.</b> Nothing can be sent to it, by people or automations, until the tag is off. Commands it has not answered are cancelled.</span></label>
        <label class="full check"><input v-model="form.kind" type="radio" value="caution" /> <span><b>Caution.</b> People see the note and are asked before they send something.</span></label>
        <label class="full">Note <input v-model="form.note" required maxlength="500" placeholder="Why, and who to ask" autofocus /></label>
        <p class="hint full">You or an admin of its workspace can take it off. This stops commands from here only: lock the equipment itself before you work on it.</p>
        <div class="modal-foot"><button type="button" class="secondary" @click="adding = false">Cancel</button><button type="submit">Add tag</button></div>
      </form>
    </Modal>
  </div>
</template>
