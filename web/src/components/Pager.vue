<script setup lang="ts">
const props = defineProps<{ total: number; size: number }>()
const page = defineModel<number>({ required: true })
const last = () => Math.max(0, Math.ceil(props.total / props.size) - 1)
</script>

<template>
  <nav v-if="total > size" class="pager" aria-label="Pages of the list">
    <span>{{ (page * size + 1).toLocaleString() }} to {{ Math.min(total, (page + 1) * size).toLocaleString() }} of {{ total.toLocaleString() }}</span>
    <button type="button" class="secondary small" :disabled="page === 0" @click="page--">Previous</button>
    <button type="button" class="secondary small" :disabled="page >= last()" @click="page++">Next</button>
  </nav>
</template>
