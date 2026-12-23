import { onMounted, onUnmounted, ref, type Ref } from 'vue'
import { niceTicks } from '../widgets/format'

export const ms = (s: string) => new Date(s).getTime()
export const LEFT = 56
export const RIGHT = 12

// The width of an element, followed as it changes.
export function useWidth(box: Ref<HTMLElement | null>) {
  const width = ref(700)
  let watcher: ResizeObserver | null = null
  onMounted(() => {
    watcher = new ResizeObserver(([e]) => e!.contentRect.width > 0 && (width.value = e!.contentRect.width))
    watcher.observe(box.value!)
  })
  onUnmounted(() => watcher?.disconnect())
  return width
}

export function scale(values: number[], area: { y: number; h: number }) {
  let lo = Infinity
  let hi = -Infinity
  for (const v of values) (lo = Math.min(lo, v)), (hi = Math.max(hi, v))
  if (!Number.isFinite(lo)) return null
  if (lo === hi) (lo -= Math.abs(lo) * 0.1 || 1), (hi += Math.abs(hi) * 0.1 || 1)
  const pad = (hi - lo) * 0.08
  ;(lo -= pad), (hi += pad)
  return {
    y: (v: number) => area.y + area.h - ((v - lo) / (hi - lo)) * area.h,
    value: (y: number) => lo + ((area.y + area.h - y) / area.h) * (hi - lo),
    step: (hi - lo) / area.h, // value of one pixel
    ticks: niceTicks(lo, hi, 3),
  }
}
