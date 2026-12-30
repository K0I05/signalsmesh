/// <reference types="vite/client" />
declare module '*.vue' {
  import type { DefineComponent } from 'vue'
  const component: DefineComponent<object, object, unknown>
  export default component
}
// Made from docs/ and README.md by help-plugin.ts.
declare module 'virtual:help-index' {
  export const groups: { title: string; pages: { slug: string; title: string; about: string }[] }[]
  export const headings: Record<string, { id: string; text: string; level: number }[]>
}
declare module 'virtual:help-pages' {
  export const pages: Record<string, string>
}
