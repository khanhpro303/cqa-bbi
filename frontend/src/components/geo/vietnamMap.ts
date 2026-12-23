import type { FeatureCollection, Geometry } from 'geojson'

// Vietnam's 34 provinces (the map the delivery settings already ship, under
// public/maps). The tracking map and the province shapes (provinceShapes.ts)
// draw it as vectors, with no tile server, so it works offline, sends no
// address anywhere, and an exported picture of it is never blocked by another
// site's images.

export interface ProvinceProperties {
  code: string
  name: string
  nameEn?: string
  /** A point well inside the province, for its label. */
  labelLng: number
  labelLat: number
}

let provinces: Promise<FeatureCollection<Geometry, ProvinceProperties>> | undefined

export function loadVietnamProvinces() {
  provinces ??= fetch(import.meta.env.BASE_URL + 'maps/vietnam-provinces.geojson')
    .then(response => {
      if (!response.ok) throw new Error('Vietnam map unavailable')
      return response.json() as Promise<FeatureCollection<Geometry, ProvinceProperties>>
    })
    .catch(error => {
      provinces = undefined
      throw error
    })
  return provinces
}

/** Where a map writes the names of the two archipelagos. */
export const archipelagos = [
  { name: 'Hoàng Sa', lng: 112, lat: 17.65 },
  { name: 'Trường Sa', lng: 114.2, lat: 12.05 },
]

// The mainland, without the far islands, so an empty map is not zoomed out.
export const mainlandBounds: [[number, number], [number, number]] = [[8.4, 102.1], [23.4, 109.6]]
