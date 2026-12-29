<script setup lang="ts">
import type { WarningNow, WarningSpec } from '../api'
import { conditionText, needText, valueText } from '../warning'
import { ago } from '../widgets/format'

// What the readings are and which conditions they meet, so that everybody
// can see why a warning is on or not.
defineProps<{ spec: WarningSpec; now: WarningNow }>()
const levelName = (s: WarningSpec, n: number) => (n ? (s.levels[n - 1]?.name ?? '') : 'No warning')
const time = (s: string) => new Date(s).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
</script>

<template>
  <div class="now-list">
    <div class="inputs">
      <div v-for="i in spec.inputs" :key="i.key" class="input" :class="{ lost: now.missing.includes(i.key) }">
        <small>{{ i.name || i.stream }}</small>
        <strong>{{ valueText(i, now.inputs[i.key]?.value) }}</strong>
        <small v-if="now.inputs[i.key]">{{ [now.inputs[i.key]!.devices > 1 || !now.inputs[i.key]!.from ? `${now.inputs[i.key]!.from} of ${now.inputs[i.key]!.devices} devices` : '', now.inputs[i.key]!.at ? ago(now.inputs[i.key]!.at) : ''].filter(Boolean).join(', ') }}</small>
      </div>
    </div>
    <ul class="levels">
      <li v-for="(l, n) in spec.levels" :key="l.key">
        <span class="mark" :class="now.levels[n]?.on ? l.severity : ''">{{ l.name }}</span>
        <small v-if="now.levels[n]?.turning" class="hint">{{ now.levels[n]!.on ? 'ends' : 'starts' }} at {{ time(now.levels[n]!.turning!) }} if it stays so</small>
        <div v-for="(g, k) in l.any" :key="k" class="group">
          <span v-if="k || g.of.length > 1" class="hint">{{ [k ? 'or' : '', needText(g.need, g.of.length)].filter(Boolean).join(' ') }}</span>
          <span v-for="(c, m) in g.of" :key="m" class="cond" :class="{ met: now.levels[n]?.any[k]?.[m]?.met, unknown: now.levels[n] && !now.levels[n]!.any[k]?.[m]?.known }">
            {{ now.levels[n]?.any[k]?.[m]?.met ? '✓' : now.levels[n]?.any[k]?.[m]?.known ? '✗' : '?' }} {{ conditionText(spec, c) }}<template v-if="now.levels[n]?.any[k]?.[m]?.error"> ({{ now.levels[n]!.any[k]![m]!.error }})</template>
          </span>
        </div>
      </li>
    </ul>
    <p v-if="$slots.default || now.worked !== now.level" class="hint">The readings say: {{ levelName(spec, now.worked) }}. <slot /></p>
  </div>
</template>

<style scoped>
.inputs { display: flex; flex-wrap: wrap; gap: 8px; margin: 10px 0; }
.input { display: flex; flex-direction: column; padding: 6px 12px; border: 1px solid var(--line); border-radius: 6px; background: var(--raised); min-width: 90px; }
.input small { color: var(--muted); }
.input strong { font-size: 16px; }
.input.lost { border-color: var(--warn-line); }
.input.lost strong { color: var(--warn-text); font-size: 14px; }
.levels { list-style: none; margin: 0; padding: 0; font-size: 14px; }
.levels li { padding: 7px 0; border-bottom: 1px solid var(--line-soft); }
.levels li:last-child { border-bottom: 0; }
.mark { font-weight: 600; margin-right: 10px; padding: 1px 8px; border-radius: 10px; background: var(--neutral); }
.mark.advisory { background: var(--st-attention); color: #1a1000; }
.mark.warning { background: var(--st-urgent); color: #fff; }
.group { display: flex; flex-wrap: wrap; gap: 2px 12px; padding: 3px 0 0 4px; }
.cond { color: var(--muted); }
.cond.met { color: var(--strong); font-weight: 600; }
.cond.unknown { color: var(--warn-text); }
</style>
