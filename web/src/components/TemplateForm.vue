<script setup lang="ts">
import { ref } from 'vue'
import { api, type SystemDesign, type SystemTemplate } from '../api'
import { say } from '../dialogs'
import { current } from '../workspace'
import DesignEditor from './DesignEditor.vue'
import Modal from './Modal.vue'

const props = defineProps<{ template?: SystemTemplate }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const name = ref(props.template?.name ?? '')
const design = ref<SystemDesign>(props.template ? JSON.parse(JSON.stringify(props.template.design)) : { type: '', by: 'site', parts: [{ key: 'new_1', name: '' }] })
const error = ref('')
async function save() {
  error.value = ''
  try {
    if (props.template) await api.updateSystemTemplate(props.template.id, { name: name.value, design: design.value })
    else await api.createSystemTemplate(current.value, { name: name.value, design: design.value })
    say('Template saved')
    emit('saved')
  } catch (e) {
    error.value = (e as Error).message
  }
}
</script>

<template>
  <Modal help="systems#make-your-own-template" :title="template ? `Template ${template.name}` : 'Add a template'" v-model:error="error" wide @close="emit('close')">
    <p v-if="template?.systems" class="hint">{{ template.systems === 1 ? 'One system follows this template and changes' : `${template.systems} systems follow this template and change` }} with it.</p>
    <form class="form" @submit.prevent="save">
      <label class="full">Name of the template <input v-model="name" required maxlength="200" /></label>
      <DesignEditor v-model="design" template />
      <div class="modal-foot"><button type="button" class="secondary" @click="emit('close')">Cancel</button><button type="submit">Save template</button></div>
    </form>
  </Modal>
</template>
