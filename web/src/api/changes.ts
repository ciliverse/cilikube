import { api, getClusterId } from '@/lib/api'

export type FieldChange = { field: string; values: [string, string, string] }
export type Preview = { dryRun: true; approvalRequired?: boolean; changes: FieldChange[]; truncated: boolean }
export type Revision = {
  name: string; uid: string; version: string; number: number; created: string; images: string[]; current: boolean
}
export type History = { uid: string; version: string; revisions: Revision[]; changes?: FieldChange[]; truncated?: boolean }

export function resourcePath(resource: string, namespace?: string, name?: string) {
  const ns = namespace ? '/namespaces/' + encodeURIComponent(namespace) : ''
  return '/api/v1' + ns + '/' + resource + (name ? '/' + encodeURIComponent(name) : '')
}

export async function changeResource<T>(clusterId: string, path: string, method: 'post' | 'put', data: unknown, preview: boolean, batchId?: string) {
  if (!clusterId || getClusterId() !== clusterId) throw new Error('Cluster changed')
  const res = await api.request({ method, url: path + (preview ? '/_preview' : ''), params: { clusterId, batch_id: batchId }, data })
  const result = res.data?.data
  if (![0, 200].includes(res.data?.code) || (preview && (result?.dryRun !== true || !Array.isArray(result.changes)))) {
    throw new Error('Unexpected response. Check the API version.')
  }
  return result as T
}
