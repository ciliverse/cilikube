import type { ResourcePage } from '../api/resources'

export type Favorite = { uid: string; namespace: string }
export const favoriteLimit = 25
type Metadata = { uid?: unknown; namespace?: unknown }
export const validUID = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/
const validNamespace = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/

export function favoriteOf(meta?: Metadata): Favorite | undefined {
  const uid = meta?.uid
  const namespace = meta?.namespace ?? ''
  if (typeof uid !== 'string' || !validUID.test(uid) || typeof namespace !== 'string' ||
    (namespace !== '' && !validNamespace.test(namespace))) return
  return { uid, namespace }
}

function parseList(raw: string | null): unknown[] {
  if (!raw || raw.length > 8192) return []
  try {
    const result: unknown = JSON.parse(raw)
    return Array.isArray(result) ? result : []
  } catch {
    return []
  }
}

export function parseFavorites(raw: string | null): Favorite[] {
  const result = new Map<string, Favorite>()
  for (const item of parseList(raw)) {
    if (!item || typeof item !== 'object') continue
    const fav = favoriteOf(item)
    if (fav && !result.has(fav.uid)) result.set(fav.uid, fav)
    if (result.size === favoriteLimit) break
  }
  return [...result.values()]
}

export function parseHiddenColumns(raw: string | null): string[] {
  return [...new Set(parseList(raw).filter((key): key is string =>
    typeof key === 'string' && /^[a-zA-Z][a-zA-Z0-9_-]{0,63}$/.test(key) && key !== 'name'))].slice(0, 64)
}

export function columnLocked(key: string, allNamespaces: boolean) {
  return key === 'name' || key === '_actions' || (allNamespaces && key === 'ns')
}

// A cross-page favorites view never falls back to an unfiltered list, even
// when a server does not yet understand matchUID or access changes mid-scan.
export class FavoritePageError extends Error {}

export async function collectFavorites(
  favorites: Favorite[],
  load: (cursor: string) => Promise<ResourcePage>,
): Promise<ResourcePage> {
  const remaining = new Map(favorites.map(fav => [fav.uid, fav.namespace]))
  const items: ResourcePage['items'] = []
  const budgets: NonNullable<ResourcePage['budgets']> = {}
  const seen = new Set<string>()
  let cursor = ''
  while (remaining.size > 0) {
    if (seen.has(cursor) || seen.size >= 100) throw new FavoritePageError()
    seen.add(cursor)
    const page = await load(cursor)
    for (const item of page.items) {
      const ref = favoriteOf(item?.metadata)
      if (!ref || remaining.get(ref.uid) !== ref.namespace) throw new FavoritePageError()
      remaining.delete(ref.uid)
      items.push(item)
      const key = ref.namespace + '/' + item.metadata.name
      const budget = page.budgets?.[key]
      if (budget) budgets[key] = budget
    }
    cursor = page.metadata?.continue || ''
    if (!cursor) break
  }
  return { items, budgets }
}

export type ResourceVisit = {
  filter: { name: string; labels: string }
  limit: number
  history: string[]
  live: boolean
  favoritesOnly: boolean
  uid: string
  top: number
  left: number
}

// Only in this tab's JS heap. Never put a continuation token, query, object,
// checked row or dialog in browser history or persistent preferences.
const visits = new Map<string, { at: number; visit: ResourceVisit }>()
const visitLife = 5 * 60_000
const maxVisits = 20

export function saveResourceVisit(key: string, visit: ResourceVisit, now = Date.now()) {
  visits.delete(key)
  if (JSON.stringify(visit).length > 128 * 1024) return
  if (visits.size >= maxVisits) visits.delete(visits.keys().next().value!)
  visits.set(key, { at: now, visit })
}

export function readResourceVisit(key: string, now = Date.now()) {
  for (const [id, value] of visits) {
    if (now - value.at >= visitLife || now < value.at) visits.delete(id)
  }
  return visits.get(key)?.visit
}

export function clearResourceVisits() {
  visits.clear()
}
