import type { DashboardVariable } from '../api'

// The label-picking variable a label value stands for: "$building".
const refOf = (value: string, vars: DashboardVariable[]) => (value.startsWith('$') ? vars.find((v) => v.by && v.name === value.slice(1)) : undefined)

// labelsFor puts what is picked in place of $name. It returns null while a
// name it needs has nothing picked: then no device fits.
export function labelsFor(labels: Record<string, string>, vars: DashboardVariable[], picks: Record<string, string>): Record<string, string> | null {
  const out: Record<string, string> = {}
  for (const [k, value] of Object.entries(labels)) {
    const v = refOf(value, vars)
    if (v && !picks[v.name]) return null
    out[k] = v ? picks[v.name]! : value
  }
  return out
}

// The variables something depends on, with those their labels need in turn.
export function usedVariables(sources: { variable?: string; labels?: Record<string, string> }[], vars: DashboardVariable[]): Set<string> {
  const used = new Set<string>()
  const add = (v?: DashboardVariable) => {
    if (!v || used.has(v.name)) return
    used.add(v.name)
    follow(v.labels)
  }
  const follow = (labels: Record<string, string> = {}) => Object.values(labels).forEach((x) => add(refOf(x, vars)))
  for (const s of sources) {
    add(vars.find((v) => v.name === s.variable))
    follow(s.labels)
  }
  return used
}
