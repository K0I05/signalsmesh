import type { SignalPhase } from './api'

// Words and colours of the signal performance charts.

export const WHY = {
  gap_out: { name: 'Gapped out', about: 'the traffic had passed', color: '#00b894' },
  max_out: { name: 'Maxed out', about: 'it reached its longest green', color: '#f47230' },
  force_off: { name: 'Forced off', about: 'the coordinated plan ended it', color: '#257de0' },
}
export const UNKNOWN = { name: 'Not known', about: 'the controller does not say', color: '#829ab1' }
export type Why = keyof typeof WHY

// The lights a vehicle can come on.
export const LIGHT = { green: '#00b894', yellow: '#f2a600', red: '#ec4647' }

const share = (part: number, whole: number) => (whole ? (100 * part) / whole : null)
export const atLimit = (p: SignalPhase) => share(p.maxOuts + p.forceOffs, p.gapOuts + p.maxOuts + p.forceOffs)
export const onGreen = (p: SignalPhase) => (p.counted ? share(p.onGreen, p.vehicles) : null)
// The share of the time that the phase is green, which is also the share of
// vehicles that would come on green if they came evenly.
export const greenTime = (p: SignalPhase) => share(p.cycleGreen, p.cycleSeconds)
export const pct = (v: number | null) => (v === null ? '–' : v > 0 && v < 0.5 ? '<1%' : `${Math.round(v)}%`)
export const mean = (sum: number, n: number, unit = ' s') => (n ? `${(sum / n).toFixed(1)}${unit}` : '–')

export interface Finding {
  phase: number
  text: string
}

// findings are the few things worth a look, each with the numbers behind it.
// They need enough greens or vehicles to mean something.
export function findings(phases: SignalPhase[]): Finding[] {
  const out: (Finding & { weight: number })[] = []
  for (const p of phases) {
    const failed = share(p.failed, p.checked) ?? 0
    if (p.checked >= 10 && failed >= 10) {
      const spare = phases.filter((q) => q !== p && q.gapOuts + q.maxOuts + q.forceOffs >= 10 && (atLimit(q) ?? 100) < 20 && !q.failed).map((q) => q.phase)
      out.push({
        phase: p.phase,
        weight: 100 + failed,
        text:
          `Phase ${p.phase} left vehicles waiting after ${p.failed} of ${p.checked} greens.` +
          (spare.length ? ` Phase${spare.length > 1 ? 's' : ''} ${spare.join(', ')} mostly ended early, so there may be green time to move.` : ''),
      })
    }
    const got = onGreen(p)
    const even = greenTime(p)
    if (got !== null && even !== null && p.vehicles >= 30 && got < even - 10)
      out.push({
        phase: p.phase,
        weight: even - got,
        text: `On phase ${p.phase}, ${pct(got)} of vehicles come on green although it is green ${pct(even)} of the time. They come at the wrong moment, so look at its offset.`,
      })
  }
  return out.sort((a, b) => b.weight - a.weight).slice(0, 4)
}
