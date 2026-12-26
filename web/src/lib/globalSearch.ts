import { createReadQueue } from './readQueue'
import { listResourcePage, type PageRequest } from '@/api/resources'

export const searchKinds = {
  pods: 'Pod', deployments: 'Deployment', services: 'Service', statefulsets: 'StatefulSet', nodes: 'Node',
} as const
export type SearchKind = keyof typeof searchKinds
export const kinds = Object.keys(searchKinds) as SearchKind[]

export function searchHits(kind: SearchKind, items: any[], needle: string) {
  const result = []
  for (const item of items) {
    const { name, namespace } = item.metadata || {}
    if (!name || !name.toLowerCase().includes(needle.toLowerCase())) continue
    const ns = kind === 'nodes' ? undefined : namespace
    if (kind !== 'nodes' && !ns) continue
    const path = ns ? '/' + encodeURIComponent(ns) : ''
    result.push({ kind: searchKinds[kind], name, namespace: ns, to: '/' + kind + path + '/' + encodeURIComponent(name) })
  }
  return result
}

const queue = createReadQueue(6)
export function searchPage(request: PageRequest, signal: AbortSignal) {
  return queue(signal, () => listResourcePage({ ...request, namesOnly: true }, signal))
}
