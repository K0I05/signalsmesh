<script setup lang="ts">
import { computed } from 'vue'
import type { Relation, Thing } from '../api'
import { BOX, draw, links, HIDDEN, verb } from '../relations'

// Things as boxes, sources on the left, with a line for each relationship.
const props = defineProps<{ links: ReturnType<typeof links>; things: Record<string, Thing>; picked?: string; affected: string[] }>()
const emit = defineEmits<{ pick: [id: string] }>()
const d = computed(() => draw(props.links, props.things))
const hit = computed(() => new Set([props.picked, ...props.affected]))
const dim = (id: string) => !!props.picked && !hit.value.has(id)
const on = (r: Relation) => !!props.picked && r.kind !== 'measures' && hit.value.has(r.from ?? '') && hit.value.has(r.to ?? '')
const short = (s: string) => (s.length > 21 ? s.slice(0, 20) + '…' : s)
const words = (w: { relation: Relation }) =>
  `${w.relation.from ? props.things[w.relation.from]?.name : HIDDEN} ${verb(w.relation)} ${w.relation.to ? props.things[w.relation.to]?.name : HIDDEN}`
</script>

<template>
  <div class="rel-scroll">
    <svg :viewBox="`-8 -8 ${d.width + 16} ${d.height + 16}`" :style="{ width: `${d.width + 16}px`, minWidth: `${(d.width + 16) * 0.72}px` }" role="group" aria-label="Diagram of the relationships">
      <defs>
        <marker id="rel-tip" viewBox="0 0 8 8" refX="7.5" refY="4" markerWidth="12" markerHeight="12" markerUnits="userSpaceOnUse" orient="auto"><path d="M0 0.5 8 4 0 7.5z" class="rel-tip" /></marker>
        <marker id="rel-tip-on" viewBox="0 0 8 8" refX="7.5" refY="4" markerWidth="12" markerHeight="12" markerUnits="userSpaceOnUse" orient="auto"><path d="M0 0.5 8 4 0 7.5z" class="rel-tip on" /></marker>
      </defs>
      <g v-for="w in d.wires" :key="w.id" :class="['rel-wire', w.relation.kind, { on: on(w.relation), dim: picked && !on(w.relation) }]">
        <title>{{ words(w) }}</title>
        <path :d="w.path" :marker-end="on(w.relation) ? 'url(#rel-tip-on)' : 'url(#rel-tip)'" />
        <text :x="w.lx" :y="w.ly + 4">{{ w.label }}</text>
      </g>
      <g
        v-for="b in d.boxes" :key="b.id" :transform="`translate(${b.x} ${b.y})`"
        :class="['rel-box', b.thing?.alarm && `rel-${b.thing.alarm}`, { picked: b.id === picked, hidden: !b.thing, dim: dim(b.id), hit: picked && b.id !== picked && hit.has(b.id) }]"
        :role="b.thing && 'button'" :tabindex="b.thing ? 0 : undefined" :aria-pressed="b.thing && b.id === picked"
        @click="b.thing && emit('pick', b.id)" @keydown.enter="b.thing && emit('pick', b.id)" @keydown.space.prevent="b.thing && emit('pick', b.id)"
      >
        <title>{{ b.thing?.name ?? HIDDEN }}{{ b.thing?.alarm ? `, ${b.thing.alarm} alarm` : '' }}</title>
        <rect :width="BOX.w" :height="BOX.h" rx="7" />
        <text x="12" y="20" class="rel-name">{{ b.thing ? short(b.thing.name) : 'Not shared with you' }}</text>
        <text x="12" y="36" class="rel-type">{{ b.thing ? (b.thing.alarm ? `${b.thing.alarm} alarm` : (b.thing.type ?? b.thing.kind).replace(/-/g, ' ')) : 'another workspace' }}</text>
      </g>
    </svg>
  </div>
</template>
