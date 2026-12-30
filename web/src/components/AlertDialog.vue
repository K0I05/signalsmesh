<script setup lang="ts">
import { ref, watch } from 'vue'
import { api, type WeatherAlert } from '../api'
import AlertText from './AlertText.vue'
import Modal from './Modal.vue'

// One official weather alert, also for a while after it is over.
const props = defineProps<{ source: string; id: string; language?: string }>()
const emit = defineEmits<{ close: [] }>()
const alert = ref<WeatherAlert>()
const error = ref('')
watch(() => [props.source, props.id], async () => {
  try {
    alert.value = await api.weatherAlert(props.source, props.id)
  } catch (e) {
    error.value = (e as Error).message
  }
}, { immediate: true })
</script>

<template>
  <Modal :title="alert?.words[language ?? 'en']?.name ?? alert?.words.en?.name ?? 'Weather alert'" wide v-model:error="error" @close="emit('close')">
    <AlertText v-if="alert" :alert="alert" :language="language" />
    <p v-else-if="!error" class="hint">Loading…</p>
  </Modal>
</template>
