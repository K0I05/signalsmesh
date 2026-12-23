<script setup lang="ts">
import { computed } from 'vue'
import { current, currentWorkspace, pick, scope, tree } from '../workspace'

// Under an empty list on a page that shows one workspace at a time: the
// workspaces inside may have what the user is looking for.
const inside = computed(() => tree.value.filter((t) => t.ws.id !== current.value && scope.value.has(t.ws.id)).slice(0, 8))
</script>

<template>
  <p v-if="inside.length" class="hint inside">
    This page only lists what belongs to {{ currentWorkspace?.name }} itself. Look in
    <template v-for="(t, i) in inside" :key="t.ws.id">{{ i ? ', ' : '' }}<button type="button" class="link" @click="pick(t.ws.id)">{{ t.ws.name }}</button></template>.
  </p>
</template>
