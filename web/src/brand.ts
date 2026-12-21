import { computed, reactive } from 'vue'
import { api, type Branding } from './api'

// brand is the white-label look, loaded once for the whole app.
export const brand = reactive<Branding>({ name: 'SignalsMesh' })

// logo is the uploaded logo, or the SignalsMesh mark when the host keeps the default name.
export const logo = computed(() => brand.logoUrl || (brand.name === 'SignalsMesh' ? '/mark.svg' : ''))

export async function loadBrand() {
  try {
    Object.assign(brand, await api.branding())
  } catch {
    /* keep the default */
  }
  document.title = brand.name
  if (brand.primaryColor) document.documentElement.style.setProperty('--accent', brand.primaryColor)
}
