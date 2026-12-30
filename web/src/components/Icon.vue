<script setup lang="ts">
// Line icons drawn on a 20 by 20 grid.
const SHAPES: Record<string, string> = {
  overview: 'M3 9.5 10 4l7 5.5M5 8.5V16h10V8.5M8.5 16v-4h3v4',
  systems: 'M10 7.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 1 0 0-5M3 3h3.5v3.5H3zM13.5 3H17v3.5h-3.5zM3 13.5h3.5V17H3zM13.5 13.5H17V17h-3.5zM6.5 6.5l1.7 1.7M13.5 6.5l-1.7 1.7M6.5 13.5l1.7-1.7M13.5 13.5l-1.7-1.7',
  dashboards: 'M3 3.5h6v7H3zM11 3.5h6v4h-6zM11 9.5h6v7h-6zM3 12.5h6v4H3z',
  alarms: 'M5 13.5V9a5 5 0 0 1 10 0v4.5l1.5 1.5h-13zM8.5 17h3',
  calibrations: 'M3 14a7 7 0 0 1 14 0M10 14l3-5M10 4.5v1.5M4 14h1M15 14h1',
  log: 'M4 3h10.5v14H4zM7 7h4.5M7 10h4.5M7 13h3M16.5 5v9',
  approvals: 'M3 4h14v9H9.5L6 16.5V13H3zM7 8.3l2.2 2.2 4-4',
  incidents: 'M10 3.5 17.5 16.5h-15zM10 8.5v3.5M10 14.2v.1',
  work: 'M3 16.5h14M5.5 16.5 9 3.5h2l3.5 13M7.6 9h4.8M6.6 12.7h6.8',
  devices: 'M6 6h8v8H6zM8 3v3M12 3v3M8 14v3M12 14v3M3 8h3M3 12h3M14 8h3M14 12h3',
  assets: 'M10 17.5s5-5 5-9a5 5 0 0 0-10 0c0 4 5 9 5 9zM8.2 8.5a1.8 1.8 0 1 0 3.6 0 1.8 1.8 0 1 0-3.6 0',
  relations: 'M2.5 8h4.5v4H2.5zM13 3h4.5v4H13zM13 13h4.5v4H13zM7 10h3M13 5h-3v10h3',
  cameras: 'M3 6h3.5L8 4h4l1.5 2H17v10H3zM7 10.8a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
  road: 'M7 2.5L3 17.5M13 2.5l4 15M10 3.5v2.5M10 8.8v2.5M10 14.2v2.8',
  weather: 'M5.8 11.5a3.2 3.2 0 0 1 .3-6.4 4.3 4.3 0 0 1 8.2 1 2.8 2.8 0 0 1-.3 5.4M10.8 9l-2.6 4h3.6l-2.6 4',
  winter: 'M10 2.5v15M3.5 6.25l13 7.5M16.5 6.25l-13 7.5M7.8 3.6 10 5.6l2.2-2M7.8 16.4l2.2-2 2.2 2',
  buildings: 'M4 17.5V3.5h8v14M12 8h4.5v9.5M2.5 17.5h15M6.5 7h.1M9.5 7h.1M6.5 10h.1M9.5 10h.1M7 17.5V14h2v3.5M14.3 11h.1M14.3 14h.1',
  fields: 'M10 17.5V8M10 11c0-3 2-5 5.5-5 0 3.5-2 5.5-5.5 5M10 9c0-3-2-5-5.5-5 0 3.5 2 5.5 5.5 5M3.5 17.5h13',
  signals: 'M6.5 2.5h7v15h-7zM8.8 6a1.2 1.2 0 1 0 2.4 0 1.2 1.2 0 1 0-2.4 0M8.8 10a1.2 1.2 0 1 0 2.4 0 1.2 1.2 0 1 0-2.4 0M8.8 14a1.2 1.2 0 1 0 2.4 0 1.2 1.2 0 1 0-2.4 0',
  vehicles: 'M2.5 5h9v8.5h-9zM11.5 8h3.2l2.8 2.8v2.7h-6zM4.3 14.5a1.7 1.7 0 1 0 3.4 0 1.7 1.7 0 1 0-3.4 0M12.3 14.5a1.7 1.7 0 1 0 3.4 0 1.7 1.7 0 1 0-3.4 0',
  ask: 'M3 4h14v9.5H9L5.5 17v-3.5H3zM7 7.5h6M7 10h4',
  flows: 'M3 4h4v4H3zM13 4h4v4h-4zM8 12h4v4H8zM7 6h6M5 8v3h3M15 8v3h-3',
  calculations: 'M4 5h5M6.5 2.5v5M12 5h5M4 12.5l4 4M8 12.5l-4 4M12 13h5M12 16h5',
  automations: 'M11 2.5 4.5 11.5H9L8 17.5l7-9.5h-4.5z',
  types: 'M3.5 3.5h6l7 7-6 6-7-7zM6.7 6.7h.1',
  edge: 'M3 3.5h14v6H3zM5.8 6.5h.1M8.3 6.5h.1M10 9.5v3M4.5 12.5h11M4.5 12.5v2M15.5 12.5v2M10 12.5v2M3 14.5h3V17H3zM8.5 14.5h3V17h-3zM14 14.5h3V17h-3z',
  firmware: 'M10 12.5V3M6.5 6.5 10 3l3.5 3.5M3.5 12v4.5h13V12',
  lorawan: 'M10 10v7M7.5 17h5M6.8 12.5a4.5 4.5 0 1 1 6.4 0M4.3 15a8 8 0 1 1 11.4 0',
  integrations: 'M7 3v4M13 3v4M5 7h10v3a5 5 0 0 1-10 0zM10 15v3',
  workspaces: 'M8 3h4v4H8zM3 13h4v4H3zM13 13h4v4h-4zM10 7v3M5 13v-3h10v3',
  sharing: 'M5 10l9-5M5 10l9 5M3 10a2 2 0 1 0 4 0 2 2 0 1 0-4 0M13 4.5a2 2 0 1 0 4 0 2 2 0 1 0-4 0M13 15.5a2 2 0 1 0 4 0 2 2 0 1 0-4 0',
  reports: 'M5 2.5h7l3.5 3.5v11.5H5zM12 2.5V6h3.5M7.5 14v-2M10 14V9M12.5 14v-3',
  packs: 'M3 6.5 10 3l7 3.5v7L10 17l-7-3.5zM3 6.5l7 3.5 7-3.5M10 10v7',
  admin: 'M10 2.5 16 5v4.5c0 4-2.6 6.7-6 8-3.4-1.3-6-4-6-8V5zM7.5 9.5l2 2 3.5-3.5',
  help: 'M2.5 10a7.5 7.5 0 1 0 15 0 7.5 7.5 0 1 0-15 0M7.7 7.8a2.3 2.3 0 1 1 3.4 2c-.8.4-1.1.9-1.1 1.7M10 14h.1',
  search: 'M3.5 8.5a5 5 0 1 0 10 0 5 5 0 1 0-10 0M12.2 12.2 17 17',
}
defineProps<{ name: string }>()
</script>

<template>
  <svg class="icon" viewBox="0 0 20 20" width="18" height="18" aria-hidden="true"><path :d="SHAPES[name]" /></svg>
</template>
