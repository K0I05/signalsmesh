import type { LoRaField } from './api'

// Fields are written one per line: stream offset type [scale]
export const fieldsText = (fs?: LoRaField[]) => (fs ?? []).map((f) => `${f.stream} ${f.offset} ${f.type}${f.scale && f.scale !== 1 ? ' ' + f.scale : ''}`).join('\n')
export function parseFields(text: string): LoRaField[] {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const [stream, offset, type, scale] = l.split(/\s+/)
      return { stream, offset: Number(offset), type: type ?? 'uint8', scale: scale ? Number(scale) : undefined }
    })
}
