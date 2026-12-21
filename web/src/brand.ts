import { reactive } from 'vue'
import { api, type Branding } from './api'

// brand is the white-label look, loaded once for the whole app.
export const brand = reactive<Branding>({ name: 'SignalsMesh' })

export async function loadBrand() {
  try {
    Object.assign(brand, await api.branding())
  } catch {
    /* keep the default */
  }
  document.title = brand.name
  if (brand.primaryColor) document.documentElement.style.setProperty('--accent', brand.primaryColor)
}
