<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, type Affects } from '../api'
import { HIDDEN } from '../relations'

// What trouble with one thing reaches, in the order in which it comes.
const props = defineProps<{ thing: string; name: string; bump?: number; at?: string }>()
const emit = defineEmits<{ loaded: [ids: string[]]; pick: [id: string] }>()
const got = ref<Affects>()
const error = ref('')
watch(
  () => [props.thing, props.bump, props.at] as const,
  async ([id, , at], old) => {
    if (old && old[0] !== id) got.value = undefined
    error.value = ''
    try {
      const a = await api.affects(id, props.at)
      if (id !== props.thing || at !== props.at) return
      got.value = a
      emit('loaded', a.items.flatMap((x) => (x.id ? [x.id] : [])))
    } catch (e) {
      error.value = (e as Error).message
    }
  },
  { immediate: true },
)
const how: Record<string, string> = { feeds: 'is fed by', controls: 'is controlled by', serves: 'is served by' }
const names = computed(() => Object.fromEntries((got.value?.items ?? []).flatMap((x) => (x.id ? [[x.id, x.name!]] : []))))
// Each below the one it comes through.
const rows = computed(() => {
  const all = got.value?.items ?? []
  const out: typeof all = []
  const under = (id: string) => {
    for (const x of all) {
      if (x.from !== id || out.includes(x)) continue
      out.push(x)
      if (x.id) under(x.id)
    }
  }
  under(props.thing)
  for (const x of all) if (!out.includes(x)) (out.push(x), x.id && under(x.id)) // through something hidden
  return out
})
const source = (id: string | null) => (id === props.thing ? props.name : id ? (names.value[id] ?? '') : 'something hidden')
</script>

<template>
  <p v-if="error" class="error">{{ error }}</p>
  <template v-if="got">
    <p v-for="c in got.causes" :key="c.id" class="card notice rel-cause">Its alarm {{ at ? 'was' : 'is' }} likely because of <b>{{ c.ruleName }}</b> on <button type="button" class="link" @click="emit('pick', c.resourceId)">{{ c.resourceName }}</button>.</p>
    <p v-if="!got.items.length" class="hint">Nothing {{ at ? 'depended' : 'depends' }} on it, as far as the relationships say.</p>
    <ol v-else class="rel-affects">
      <li v-for="(x, i) in rows" :key="i" :style="{ marginLeft: `${Math.min(x.depth - 1, 6) * 14}px` }">
        <button v-if="x.id" type="button" class="link name" @click="emit('pick', x.id)">{{ x.name }}</button><span v-else class="muted">{{ HIDDEN }}</span>
        <span v-if="x.alarm" class="pill" :class="'sev-' + x.alarm">{{ x.alarm }}</span>
        <small>{{ x.medium ? `gets ${x.medium} from` : how[x.via] }} {{ source(x.from) }}<template v-if="x.partly">. Another source still feeds it</template></small>
      </li>
    </ol>
    <p v-if="got.cut" class="hint">There is more, which is left out here.</p>
  </template>
</template>
