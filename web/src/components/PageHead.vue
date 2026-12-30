<script setup lang="ts">
import { currentWorkspace } from '../workspace'
import HelpButton from './HelpButton.vue'

// A page's title and what it is for, with its main buttons on the right.
// scoped says which workspace the page is about.
defineProps<{ title: string; scoped?: boolean }>()
</script>

<template>
  <header class="page-head">
    <div>
      <p v-if="scoped && currentWorkspace" class="page-scope">{{ currentWorkspace.name }}</p>
      <h1>{{ title }} <HelpButton /></h1>
      <p v-if="$slots.default" class="page-about"><slot /></p>
    </div>
    <div v-if="$slots.actions" class="page-actions"><slot name="actions" /></div>
  </header>
</template>
