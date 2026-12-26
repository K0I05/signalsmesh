<script setup lang="ts">
import { ref, watchEffect } from 'vue'
import type { Page, Picture, SignInfo } from '../sign'

// One page of a message as the sign shows it: a dot for each of its pixels.
const props = defineProps<{ info: SignInfo; page: Page; picture?: Picture; label: string }>()
const canvas = ref<HTMLCanvasElement>()
const DOT = 6

const parse = (hex: string) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16))
async function pixelsOf(p: Picture, w: number, h: number) {
  const img = new Image()
  img.src = `data:image/png;base64,${p.png}`
  await img.decode()
  const c = Object.assign(document.createElement('canvas'), { width: w, height: h }).getContext('2d')!
  c.drawImage(img, 0, 0)
  return c.getImageData(0, 0, w, h).data
}

let turn = 0
watchEffect(async () => {
  const el = canvas.value
  const { info, page, picture } = props
  const c = el?.getContext('2d')
  if (!el || !c) return
  const mine = ++turn
  const g = page.graphic
  const pixels = g && picture?.png ? await pixelsOf(picture, g.w, g.h).catch(() => null) : null
  if (mine !== turn) return
  const W = info.width!
  const H = info.height!
  const text = parse(info.color)
  const face = new Map<number, string>()
  const put = (x: number, y: number, rgb: number[]) => x >= 0 && y >= 0 && x < W && y < H && face.set(y * W + x, `rgb(${rgb.join()})`)
  if (g && pixels)
    for (let i = 0; i < g.w * g.h; i++) {
      let rgb = [...pixels.slice(4 * i, 4 * i + 3)]
      if (picture!.tint) rgb = text.map((t) => Math.floor((t * rgb[0]!) / 255))
      if (pixels[4 * i + 3]! > 127 && rgb.some(Boolean)) put(g.x + (i % g.w), g.y + Math.floor(i / g.w), rgb)
    }
  for (const [x, y] of page.lit) put(x, y, text)
  el.width = W * DOT
  el.height = H * DOT
  c.fillStyle = '#0b0f14'
  c.fillRect(0, 0, el.width, el.height)
  for (let y = 0; y < H; y++)
    for (let x = 0; x < W; x++) {
      c.fillStyle = face.get(y * W + x) ?? '#1a2129'
      c.fillRect(x * DOT + 1, y * DOT + 1, DOT - 1, DOT - 1)
    }
  if (g && !pixels) {
    c.strokeStyle = '#829ab1'
    c.strokeRect(g.x * DOT + 1, g.y * DOT + 1, g.w * DOT - 2, g.h * DOT - 2)
  }
})
</script>

<template><canvas ref="canvas" class="sign-face" role="img" :aria-label="label"></canvas></template>
