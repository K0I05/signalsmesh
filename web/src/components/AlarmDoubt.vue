<script setup lang="ts">
import type { Alarm } from '../api'

// Whether an alarm rests on a reading that the quality checks doubt.
defineProps<{ alarm: Pick<Alarm, 'suspect' | 'unsure'> }>()
</script>

<template>
  <span v-if="alarm.unsure" class="pill nowrap mark-bad" title="The newest reading is bad, so nobody knows whether this is over. The alarm stays open until a good reading says so.">sensor is bad</span>
  <span v-else-if="alarm.suspect" class="pill nowrap mark-suspect" title="The quality checks marked the reading that raised this as suspect. Check it another way.">suspect reading</span>
</template>
