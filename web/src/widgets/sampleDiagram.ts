import type { Binding, Click } from './diagram'

// A small original process picture: a tank with a level, a pump, a valve
// and a temperature readout. Used by "Start from a sample".
export const SAMPLE_SVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 220">
  <rect x="0" y="0" width="400" height="220" fill="#f7f9fb"/>
  <path d="M110 160 H200 M250 160 H330 V60 H360" stroke="#829ab1" stroke-width="8" fill="none"/>
  <rect x="30" y="40" width="80" height="150" rx="6" fill="#fff" stroke="#334e68" stroke-width="3"/>
  <rect id="tank_level" x="33" y="43" width="74" height="144" rx="4" fill="#2680c2"/>
  <text id="level_text" x="70" y="30" text-anchor="middle" font-size="14" fill="#102a43">–</text>
  <g id="pump">
    <circle cx="225" cy="160" r="24" fill="#fff" stroke="#334e68" stroke-width="3"/>
    <path id="pump_rotor" d="M225 142 L231 160 L225 178 L219 160 Z M207 160 L225 154 L243 160 L225 166 Z" fill="#627d98"/>
  </g>
  <text x="225" y="206" text-anchor="middle" font-size="12" fill="#486581">pump (click)</text>
  <polygon id="valve" points="330,40 350,60 330,80 310,60" fill="#d9e2ec" stroke="#334e68" stroke-width="3"/>
  <rect x="250" y="10" width="130" height="34" rx="6" fill="#102a43"/>
  <text id="temp_text" x="315" y="33" text-anchor="middle" font-size="16" fill="#fff">–</text>
</svg>`

export const SAMPLE_BINDINGS: Binding[] = [
  { element: 'tank_level', stream: 'level', action: 'level', min: 0, max: 100, rules: '< 15 #e12d39' },
  { element: 'level_text', stream: 'level', action: 'text', unit: '%' },
  { element: 'pump_rotor', stream: 'pump', action: 'spin' },
  { element: 'pump_rotor', stream: 'pump', action: 'fill', rules: '= true #27ab83, default #627d98' },
  { element: 'valve', stream: 'valve_open', action: 'fill', rules: '= true #27ab83, = false #e12d39' },
  { element: 'temp_text', stream: 'temperature', action: 'text', unit: '°C' },
]
export const SAMPLE_CLICKS: Click[] = [{ element: 'pump', command: 'toggle_pump', confirm: true, ttl: '1m' }]
