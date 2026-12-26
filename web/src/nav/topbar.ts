import { useEffect, useState } from 'react'
import { SECTIONS, type NavGroup, type NavItem, type NavSectionId } from './definitions'

export const STYLES = ['pill', 'classic', 'minimal', 'dark'] as const
export const HEIGHTS = ['compact', 'standard', 'roomy'] as const
export const LABELS = ['both', 'text', 'icons'] as const
export const TOOLS = ['search', 'theme', 'fullscreen', 'customize'] as const

export type TopbarPrefs = {
  style: typeof STYLES[number]
  height: typeof HEIGHTS[number]
  labels: typeof LABELS[number]
  align: 'start' | 'center'
  tools: (typeof TOOLS[number])[]
  paths: string[]
}

export const DEFAULT_TOPBAR: TopbarPrefs = {
  style: 'pill',
  height: 'standard',
  labels: 'both',
  align: 'start',
  tools: ['search', 'theme', 'customize'],
  paths: SECTIONS.map(s => s.to),
}

function parse(raw: string | null): TopbarPrefs {
  if (!raw) return DEFAULT_TOPBAR
  try {
    const p = JSON.parse(raw) as Partial<TopbarPrefs>
    return {
      style: STYLES.find(v => v === p.style) ?? DEFAULT_TOPBAR.style,
      height: HEIGHTS.find(v => v === p.height) ?? DEFAULT_TOPBAR.height,
      align: p.align === 'center' ? 'center' : 'start',
      labels: LABELS.find(v => v === p.labels) ?? DEFAULT_TOPBAR.labels,
      tools: Array.isArray(p.tools) ? TOOLS.filter(v => p.tools?.includes(v)) : DEFAULT_TOPBAR.tools,
      paths: Array.isArray(p.paths)
        ? [...new Set(p.paths.filter(v => typeof v === 'string'))]
        : DEFAULT_TOPBAR.paths,
    }
  } catch {
    return DEFAULT_TOPBAR
  }
}

export function useTopbarPrefs(account: string) {
  const key = 'cilikube_topbar:' + account
  function read() {
    try {
      return parse(localStorage.getItem(key))
    } catch {
      return DEFAULT_TOPBAR
    }
  }
  const [saved, setSaved] = useState(() => ({ key, value: read() }))
  useEffect(() => {
    const sync = (event: StorageEvent) => {
      if (event.key === key || event.key === null) setSaved({ key, value: parse(event.newValue) })
    }
    window.addEventListener('storage', sync)
    return () => window.removeEventListener('storage', sync)
  }, [key])

  function save(value: TopbarPrefs) {
    setSaved({ key, value })
    try {
      localStorage.setItem(key, JSON.stringify(value))
      return true
    } catch {
      return false
    }
  }
  return { prefs: saved.key === key ? saved.value : read(), save }
}

export type Destination = NavItem & { section?: NavSectionId; group?: string }

/** Resolve saved paths against the current account's menu on every render. */
export function destinations(groups: NavGroup[]) {
  const items = new Map<string, Destination>()
  for (const section of SECTIONS) {
    items.set(section.to, { ...section, section: section.id })
  }
  for (const group of groups) {
    for (const item of group.items) {
      if (!items.has(item.to)) items.set(item.to, { ...item, group: group.titleKey })
    }
  }
  return items
}

export function pinnedItems(paths: string[], items: Map<string, Destination>) {
  return paths.map(path => items.get(path)).filter((item): item is Destination => !!item)
}
