<script setup lang="ts">
import { computed } from 'vue'
import { ago } from './format'

// Where the wind comes from, on a compass, with its speed in the middle. The
// arrow points the way the air moves: from the edge towards the middle.
interface Reading {
  n: number | null
  text: string
  old: boolean
  doubt?: string
  color: string
  word: string
  ts?: string
}
const props = defineProps<{ speed?: Reading; direction?: Reading; gust?: Reading; unit?: string }>()

const NAMES = ['N', 'NNE', 'NE', 'ENE', 'E', 'ESE', 'SE', 'SSE', 'S', 'SSW', 'SW', 'WSW', 'W', 'WNW', 'NW', 'NNW']
const at = (deg: number, r: number) => ({ x: 50 + r * Math.sin((deg * Math.PI) / 180), y: 50 - r * Math.cos((deg * Math.PI) / 180) })
const ticks = Array.from({ length: 36 }, (_, i) => {
  const a = at(i * 10, 40)
  const b = at(i * 10, i % 9 === 0 ? 35 : i % 3 === 0 ? 36.5 : 38)
  return { deg: i * 10, d: `M${a.x.toFixed(2)} ${a.y.toFixed(2)}L${b.x.toFixed(2)} ${b.y.toFixed(2)}` }
})
const letters = ['N', 'E', 'S', 'W'].map((name, i) => ({ name, ...at(i * 90, 46) }))

const calm = computed(() => props.speed?.n === 0)
const deg = computed(() => (props.direction?.n == null ? null : ((props.direction.n % 360) + 360) % 360))
const from = computed(() => (deg.value === null ? '' : `From ${NAMES[Math.round(deg.value / 22.5) % 16]}, ${Math.round(deg.value) || 360}°`))
const old = computed(() => !!props.speed?.old || !!props.direction?.old)
const where = computed(() => (props.speed?.n == null && deg.value === null ? '' : calm.value ? 'Calm' : from.value || 'Direction unknown'))
const note = computed(() => props.speed?.word || props.direction?.word || ago(props.speed?.ts ?? props.direction?.ts) || 'no data')
const said = computed(() =>
  [props.speed?.n == null ? 'Wind speed unknown' : `Wind ${props.speed.text} ${props.unit ?? ''}`, where.value, props.gust?.n != null && `gusts ${props.gust.text}`].filter(Boolean).join(', '),
)
</script>

<template>
  <figure class="w-dial w-wind" :class="{ old }" :title="speed?.doubt || direction?.doubt">
    <svg viewBox="0 0 100 100" role="img" :aria-label="said">
      <circle cx="50" cy="50" r="40" class="ring" />
      <path v-for="t in ticks" :key="t.deg" :d="t.d" class="tick" :class="{ main: t.deg % 90 === 0 }" />
      <text v-for="l in letters" :key="l.name" :x="l.x" :y="l.y + 2.6" :class="{ north: l.name === 'N' }">{{ l.name }}</text>
      <path v-if="deg !== null && !calm" class="arrow" d="M50 28L42.5 11.5L50 15L57.5 11.5Z" :transform="`rotate(${deg} 50 50)`" :style="{ fill: direction?.old ? 'var(--off)' : speed?.color }" />
      <text x="50" y="52" class="big" :textLength="(speed?.text.length ?? 0) > 5 ? 36 : undefined" lengthAdjust="spacingAndGlyphs">{{ speed?.text ?? '–' }}</text>
      <text x="50" y="60" class="unit">{{ unit }}</text>
      <text v-if="gust && gust.n !== null" x="50" y="68.5" class="gust" :class="{ old: gust.old }">gust {{ gust.text }}</text>
    </svg>
    <figcaption class="hint"><b v-if="where">{{ where }}</b>{{ where ? ' · ' : '' }}{{ note }}</figcaption>
  </figure>
</template>
