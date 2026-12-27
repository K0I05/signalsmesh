<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, type Dashboard } from '../api'
import { say } from '../dialogs'
import { mapsOf } from '../overview'
import { current } from '../workspace'
import Modal from './Modal.vue'

// Chooses which maps of the dashboards the Overview page shows. The choice is
// an option of the map's tile, so it is the same for everyone.
const props = defineProps<{ boards: Dashboard[] }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const maps = computed(() => mapsOf(props.boards, current.value).filter((m) => m.board.canEdit))
const on = ref(maps.value.filter((m) => m.widget.options?.overview).map((m) => m.key))
const error = ref('')
const busy = ref(false)

async function save() {
  busy.value = true
  error.value = ''
  try {
    for (const board of new Set(maps.value.map((m) => m.board))) {
      const mine = maps.value.filter((m) => m.board === board && !!m.widget.options?.overview !== on.value.includes(m.key))
      if (!mine.length) continue
      // As it is now: the list may be a minute old.
      const now = await api.dashboard(board.id)
      for (const w of now.spec.widgets)
        if (mine.some((m) => m.widget.id === w.id)) w.options = { ...w.options, overview: on.value.includes(`${board.id}/${w.id}`) || undefined }
      await api.saveDashboard(now)
    }
    say('Overview changed for everyone in the workspace')
    emit('saved')
    emit('close')
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <Modal v-model:error="error" title="Maps on the Overview page" @close="emit('close')">
    <form class="form" @submit.prevent="save">
      <p class="hint wide">Everyone in the workspace sees the maps you choose. They are maps of your dashboards and change with them.</p>
      <label v-for="m in maps" :key="m.key" class="check wide"><input v-model="on" type="checkbox" :value="m.key" /> {{ m.name }}</label>
      <div class="modal-foot"><button type="button" class="secondary" @click="emit('close')">Cancel</button><button type="submit" :disabled="busy">Save</button></div>
    </form>
  </Modal>
</template>
