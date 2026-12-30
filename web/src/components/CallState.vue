<script setup lang="ts">
import { ref } from 'vue'
import type { CallRun } from '../api'
import { standing } from '../calls'
import CallLog from './CallLog.vue'
import Modal from './Modal.vue'

// Under an alarm: who was texted and called, and whether somebody answered.
defineProps<{ run: CallRun }>()
const open = ref(false)
</script>

<template>
  <div class="hint call-state" :class="run.state">
    {{ standing(run) }} <button type="button" class="link" @click="open = true">Texts and calls</button>
    <div v-if="run.note" class="warn">{{ run.note }}</div>
    <Modal help="alarm-calls#what-happens-when-an-alarm-is-raised" v-if="open" :title="`Call list ${run.listName}`" wide @close="open = false"><CallLog :run="run" /></Modal>
  </div>
</template>
