<script setup lang="ts">
import type { DashboardPage, DashboardVariable, PageLink } from '../api'

// Which page a click opens, and which label values it picks there.
const props = defineProps<{ link?: PageLink; pages: DashboardPage[]; variables: DashboardVariable[]; from: string }>()
const emit = defineEmits<{ change: [link: PageLink | undefined] }>()
const val = (e: Event) => (e.target as HTMLInputElement).value
const set = (name: string, value: string) => {
  const next = { ...props.link!.set, [name]: value.trim() }
  if (!next[name]) delete next[name]
  emit('change', { page: props.link!.page, set: Object.keys(next).length ? next : undefined })
}
</script>

<template>
  <select aria-label="Page to open" :value="link?.page ?? ''" @change="emit('change', val($event) ? { ...link, page: val($event) } : undefined)">
    <option value="">Nothing</option>
    <option v-for="p in pages" :key="p.id" :value="p.id">Open {{ p.name }}</option>
  </select>
  <template v-if="link">
    <label v-for="v in variables.filter((v) => v.by)" :key="v.name">
      {{ v.title || v.name }} <input :value="link.set?.[v.name]" :placeholder="from" @input="set(v.name, val($event))" />
    </label>
  </template>
</template>
