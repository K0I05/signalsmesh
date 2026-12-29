<script setup lang="ts">
import { computed } from 'vue'
import { minutesOf, timeOf } from '../warning'

// Edits a time such as "10m" as a number of minutes.
const model = defineModel<string | undefined>()
const minutes = computed(() => (model.value ? Math.round(minutesOf(model.value) * 100) / 100 : ''))
const set = (v: string) => (model.value = v === '' || !(Number(v) > 0) ? undefined : timeOf(Number(v)))
</script>

<template><input type="number" class="num" min="0" step="any" :value="minutes" @change="set(($event.target as HTMLInputElement).value)" /></template>
