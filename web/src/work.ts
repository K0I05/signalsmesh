// Words and small sums for work zones. The values are those of the Work Zone
// Data Exchange (WZDx) version 4.2.
import type { WorkLane, WorkState, WorkZoneSpec } from './api'

type Words = [string, string][]
export const DIRECTIONS: Words = [
  ['northbound', 'Northbound'], ['eastbound', 'Eastbound'], ['southbound', 'Southbound'], ['westbound', 'Westbound'],
  ['inner-loop', 'Inner loop'], ['outer-loop', 'Outer loop'], ['undefined', 'Not a direction, such as an intersection'], ['unknown', 'Not known'],
]
export const LANE_TYPES: Words = [
  ['general', 'Travel lane'], ['shoulder', 'Shoulder'], ['exit-lane', 'Exit lane'], ['exit-ramp', 'Exit ramp'], ['entrance-lane', 'Entrance lane'], ['entrance-ramp', 'Entrance ramp'],
  ['two-way-center-turn-lane', 'Centre turn lane'], ['median', 'Median'], ['bike-lane', 'Bike lane'], ['sidewalk', 'Sidewalk'], ['parking', 'Parking'],
]
export const LANE_STATUSES: Words = [
  ['open', 'Open'], ['closed', 'Closed'], ['merge-left', 'Merges left'], ['merge-right', 'Merges right'], ['shift-left', 'Shifts left'], ['shift-right', 'Shifts right'], ['alternating-flow', 'Alternating one way'],
]
export const EFFECTS: Words = [
  ['all-lanes-closed', 'All lanes closed'], ['some-lanes-closed', 'Some lanes closed'], ['all-lanes-open', 'All lanes open'], ['alternating-one-way', 'Alternating one way'],
  ['some-lanes-closed-merge-left', 'Some lanes closed, merge left'], ['some-lanes-closed-merge-right', 'Some lanes closed, merge right'], ['some-lanes-closed-split', 'Some lanes closed, traffic splits'],
  ['all-lanes-open-shift-left', 'All lanes open, shifted left'], ['all-lanes-open-shift-right', 'All lanes open, shifted right'],
  ['flagging', 'Flaggers direct traffic'], ['temporary-traffic-signal', 'Temporary signal'], ['unknown', 'Not known'],
]
export const MOVES: Words = [['', 'Not said'], ['static', 'Stays in one place'], ['moving', 'Moves along the road'], ['planned-moving-area', 'Works within this stretch']]
export const WORK: Words = [
  ['maintenance', 'Maintenance'], ['minor-road-defect-repair', 'Small repairs'], ['surface-work', 'Paving'], ['painting', 'Line painting'], ['roadside-work', 'Beside the road'],
  ['overhead-work', 'Above the road'], ['below-road-work', 'Below the road'], ['barrier-work', 'Barriers'], ['roadway-relocation', 'Moving the road'], ['roadway-creation', 'New road'],
]
export const wordFor = (list: Words, v?: string) => list.find(([k]) => k === v)?.[1] ?? v ?? ''

export const STATE: Record<WorkState, { name: string; pill: string }> = {
  planned: { name: 'planned', pill: '' },
  active: { name: 'going on', pill: 'running' },
  overdue: { name: 'running late', pill: 'paused' },
  ended: { name: 'ended', pill: 'done' },
  cancelled: { name: 'cancelled', pill: 'cancelled' },
}

const day = (d: Date) => d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', ...(d.getFullYear() !== new Date().getFullYear() && { year: 'numeric' }) })
const time = (d: Date) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
// span says from when to when, without the second day if it is the same.
export function span(from: string, to?: string) {
  const a = new Date(from)
  if (!to) return `since ${day(a)}, ${time(a)}`
  const b = new Date(to)
  return `${day(a)}, ${time(a)} to ${a.toDateString() === b.toDateString() ? '' : `${day(b)}, `}${time(b)}`
}
export const road = (s: WorkZoneSpec) => [s.roads?.join(' / '), s.direction && s.direction !== 'unknown' && s.direction !== 'undefined' ? wordFor(DIRECTIONS, s.direction).toLowerCase() : ''].filter(Boolean).join(' ')
export const between = (s: WorkZoneSpec) => (s.from && s.to ? `${s.from} to ${s.to}` : s.from || s.to || '')

// How a lane is drawn: closed, moved or open.
export const laneClass = (l: WorkLane) => (l.status === 'closed' ? 'closed' : l.status === 'open' ? 'open' : 'moved')
const ARROW: Record<string, string> = { closed: '✕', open: '↑', 'merge-left': '↖', 'merge-right': '↗', 'shift-left': '↰', 'shift-right': '↱', 'alternating-flow': '↕' }
export const laneSign = (l: WorkLane) => ARROW[l.status] ?? ''
