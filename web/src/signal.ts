// Words shared by the panels of signal controllers and their masters.

export const CONTROLLED_BY: Record<string, string> = {
  system: 'commanded by a central system', standby: 'on its own schedule, after a command', backup: 'on its own schedule, without word from a central system',
  manual: 'set by hand', timebase: 'on its own schedule', interconnect: 'by its interconnect', interconnect_backup: 'on its own, as the interconnect failed', other: '',
}

export const planName = (p: unknown) => (typeof p === 'number' ? `pattern ${p}` : String(p))

// patternCommand says what a write to the stream pattern asked for.
export function patternCommand(value: unknown) {
  const v = value !== null && typeof value === 'object' ? (value as { section?: number; pattern?: unknown; minutes?: number }) : { pattern: value }
  const text = v.pattern == null ? 'Back to its own schedule' : `Run ${planName(v.pattern)}${v.minutes ? ` for ${v.minutes} min` : ''}`
  return v.section ? `Section ${v.section}: ${text}` : text
}

// parsePlan reads the choice in a list of patterns: 3, free or flash.
export const parsePlan = (s: string) => (/^\d+$/.test(s) ? Number(s) : s)
