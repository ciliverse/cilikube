export const widgets = ['highlights', 'clusterResources', 'nodeSnapshot', 'capabilities', 'nodeUsage', 'recentEvents'] as const
export type Widget = typeof widgets[number]
export type Layout = {
  order: Widget[]
  hidden: Widget[]
  half: Widget[]
  interval: number
}

export const defaultLayout: Layout = {
  order: [...widgets], hidden: [], half: ['nodeUsage', 'recentEvents'], interval: 30,
}

export function loadLayout(key: string): Layout {
  try {
    const data = JSON.parse(localStorage.getItem(key) || 'null')
    if (!data) return defaultLayout
    const valid = (list: unknown) => Array.isArray(list) ?
      [...new Set(list.filter((id): id is Widget => widgets.includes(id)))] : []
    const order = [...new Set([...valid(data.order), ...widgets])]
    const hidden = valid(data.hidden)
    return {
      order, hidden: hidden.length === widgets.length ? [] : hidden,
      half: valid(data.half), interval: [0, 30, 60, 120].includes(data.interval) ? data.interval : 30,
    }
  } catch {
    return defaultLayout
  }
}
