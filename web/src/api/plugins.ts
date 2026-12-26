import { apiGet, apiPut } from '@/lib/api'
import type { Catalog, Plugin, PluginReport } from '@/lib/plugins'

const admin = '/api/v1/admin/plugins'
const base = '/api/v1/plugins'

export const pluginCatalog = () => apiGet<Catalog>(admin)
export const listPlugins = () => apiGet<Plugin[]>(base)
export const pluginEntry = (plugin: Plugin, signal: AbortSignal) =>
  apiGet<{ html: string }>(base + '/' + encodeURIComponent(plugin.id) + '/entry', { digest: plugin.digest }, signal)

export function changePlugin(plugin: PluginReport, enabled: boolean) {
  return apiPut<PluginReport>(admin + '/' + encodeURIComponent(plugin.id), {
    enabled, revision: plugin.revision, digest: plugin.digest,
  })
}
