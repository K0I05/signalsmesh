<script setup lang="ts">
import type { WorkLane } from '../api'
import { LANE_STATUSES, LANE_TYPES, laneClass, laneSign, wordFor } from '../work'

// The lanes of a work zone side by side, from the left edge of the road.
defineProps<{ lanes: WorkLane[] }>()
const says = (l: WorkLane) => `${wordFor(LANE_TYPES, l.type)}: ${wordFor(LANE_STATUSES, l.status).toLowerCase()}`
</script>

<template>
  <span class="lanes" role="img" :aria-label="lanes.map(says).join(', ')">
    <span v-for="(l, i) in lanes" :key="i" :class="[laneClass(l), { narrow: l.type !== 'general' }]" :title="says(l)">{{ laneSign(l) }}</span>
  </span>
</template>
