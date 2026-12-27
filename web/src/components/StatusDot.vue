<script setup lang="ts">
import type { Status } from '../api'
import { STATUS } from '../systems'

// A colour and a sign, so that the status does not depend on the colour.
defineProps<{ status: Status }>()
</script>

<template><i class="st-dot" :class="`st-${status}`" role="img" :aria-label="STATUS[status].name" :title="STATUS[status].about">{{ STATUS[status].sign }}</i></template>
