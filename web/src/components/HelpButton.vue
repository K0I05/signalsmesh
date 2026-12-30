<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { openHelp, topicFor } from '../help'

// A ? that opens the guide about this page, or about one topic.
const props = defineProps<{ topic?: string }>()
const route = useRoute()
const at = computed(() => props.topic ?? topicFor(route.path))
</script>

<template>
  <button type="button" class="help-button" :data-help="at" aria-label="Help with this" title="Help with this (?)" @click="openHelp(at)">?</button>
</template>
