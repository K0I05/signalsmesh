<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type CallLists } from '../api'

// Picks the call list of an alarm rule.
const props = defineProps<{ workspace: string }>()
const model = defineModel<string>({ required: true })
const all = ref<CallLists>()
watch(() => props.workspace, async (ws) => (all.value = await api.callLists(ws).catch(() => undefined)), { immediate: true })
const names = computed(() => [...new Set([...(all.value?.items ?? []).map((l) => l.name), model.value])].filter(Boolean))
const missing = computed(() => !!all.value && !!model.value && !all.value.items.some((l) => l.name === model.value))
</script>

<template>
  <label class="wide">Text and call
    <select v-model="model"><option value="">Nobody</option><option v-for="n in names" :key="n" :value="n">{{ n }}</option></select>
    <span v-if="missing" class="error">There is no call list with this name, so nobody would be called. Add it under Alarms, Call lists.</span>
    <span v-else-if="model && all && !all.service" class="error">No phone service is set up yet, under Alarms, Call lists.</span>
    <span v-else-if="all && !names.length" class="hint">Add a call list under Alarms, Call lists.</span>
  </label>
</template>
