// Reads what a sign can show and what it shows now, for previews.
import { api, type Attribute } from './api'
import { compose, summary, type Composed, type Glyphs, type SignInfo } from './sign'

export interface Sign {
  id: string
  name: string
  info?: SignInfo
  glyphs?: Glyphs
  shows: string
}
export async function readSign(t: { id: string; name: string }): Promise<Sign> {
  const [attrs, latest] = await Promise.all([api.attributes(t.id).catch((): Attribute[] => []), api.latest(t.id).catch(() => null)])
  const get = (key: string) => attrs.find((a) => a.scope === 'client' && a.key === key)?.value
  const info = get('sign') as SignInfo | undefined
  const shows = String(latest?.message?.value || '') || summary(String(latest?.message_multi?.value ?? ''))
  return { ...t, info, glyphs: info?.font ? (get(`sign.font.${info.font}`) as Glyphs) : undefined, shows: latest ? shows || 'nothing' : '' }
}
// preview is how a sign would show plain text, if it says how it looks.
export const preview = (s: Sign, text?: string): Composed | undefined =>
  s.info && text !== undefined ? compose(s.info, { text, font: s.info.font ?? 0, align: 'center', graphic: 0, side: 'left' }, s.glyphs) : undefined
