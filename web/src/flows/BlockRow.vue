<script setup lang="ts" generic="T extends string">
// A row of blocks joined by arrows; the chosen one shows its fields below.
defineProps<{ blocks: { id: T; title: string; main: string; sub: string; idle?: boolean }[]; missing: Partial<Record<string, string>> }>()
const chosen = defineModel<T>({ required: true })
</script>

<template>
  <div class="blocks" role="tablist" aria-label="Steps">
    <template v-for="(b, i) in blocks" :key="b.id">
      <span v-if="i" class="arrow" aria-hidden="true">→</span>
      <button type="button" role="tab" class="block" :class="{ on: chosen === b.id, todo: missing[b.id], idle: b.idle }" :aria-selected="chosen === b.id" @click="chosen = b.id">
        <small>{{ b.title }}</small>
        <strong :title="b.main">{{ missing[b.id] ?? b.main }}</strong>
        <span>{{ b.sub || '\u00a0' }}</span>
      </button>
    </template>
  </div>
</template>
