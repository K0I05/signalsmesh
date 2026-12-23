<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { asking, notes } from '../dialogs'
import Modal from './Modal.vue'

const value = ref('')
watch(asking, (q) => (value.value = q?.input?.value ?? ''))

// As a popover, shown again for each note, so notes sit above open dialogs.
const box = ref<HTMLElement | null>(null)
watch(
  () => notes.value.at(-1)?.id,
  async (id) => {
    await nextTick()
    if (!box.value?.showPopover) return
    if (box.value.matches(':popover-open')) box.value.hidePopover()
    if (id) box.value.showPopover()
  },
)
</script>

<template>
  <Modal v-if="asking" :key="asking.title" :title="asking.title" @close="asking.answer(null)">
    <form class="ask" @submit.prevent="asking.answer(value)">
      <p v-if="asking.text">{{ asking.text }}</p>
      <label v-if="asking.input">
        {{ asking.input.label }}
        <input
          v-model="value" autofocus :type="asking.input.type ?? 'text'" :required="!asking.input.optional" :readonly="asking.input.readonly"
          :minlength="asking.input.minlength" autocomplete="off" @focus="($event.target as HTMLInputElement).select()"
        />
      </label>
      <div class="modal-foot">
        <button v-if="!asking.input?.readonly" type="button" class="secondary" @click="asking.answer(null)">Cancel</button>
        <button type="submit" :class="{ danger: asking.danger }" :autofocus="!asking.input">{{ asking.action }}</button>
      </div>
    </form>
  </Modal>
  <div ref="box" class="notes" popover="manual" role="status"><p v-for="n in notes" :key="n.id">{{ n.text }}</p></div>
</template>
