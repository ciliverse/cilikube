export type Plugin = {
  id: string
  title: string
  titleZh: string
  name: string
  version: string
  entry: string
  minVersion: string
  maxVersionExclusive: string
  minRole: string
  resources: string[]
  permissions: string[]
  legacy: boolean
  digest: string
}

export type PluginReport = Plugin & {
  active: boolean
  problem: string
  needsReview: boolean
  revision: number
  updatedAt?: string
  updatedBy?: number
}

export type Catalog = { hostVersion: string; persistent: boolean; items: PluginReport[] }
export type ObjectCoordinates = { resource: string; namespace: string; name: string }

export function pluginTitle(plugin: Plugin, language: string) {
  return (language.startsWith('zh') && plugin.titleZh) || plugin.title || plugin.name || plugin.id
}

// Never spread a caller-supplied object, even if its TypeScript type is narrow.
export function pluginContext(plugin: Plugin, clusterId: string, object?: ObjectCoordinates) {
  return {
    ...(clusterId && plugin.permissions.includes('context:cluster') && { clusterId }),
    ...(object && clusterId && plugin.permissions.includes('context:resource') && plugin.resources.includes(object.resource) &&
      { resource: object.resource, namespace: object.namespace, name: object.name }),
  }
}

export function pluginDocument(plugin: Plugin, html: string, language: string, clusterId: string, object?: ObjectCoordinates) {
  const scripted = !plugin.legacy && plugin.permissions.includes('script:inline')
  const serialized = JSON.stringify(pluginContext(plugin, clusterId, object)).replaceAll('<', '\\u003c')
  const policy = "default-src 'none'; base-uri 'none'; form-action 'none'; style-src 'unsafe-inline'; img-src data:;" +
    (scripted ? " script-src 'unsafe-inline';" : '')
  // The frame has a unique opaque origin, with no platform API bridge. Only
  // fixed lifecycle signals are accepted by its parent.
  const prelude = scripted ? '<script>' +
    'window.cilikube=Object.freeze(' + serialized + ');' +
    'addEventListener("error",e=>{e.preventDefault();parent.postMessage("ck:plugin:error","*")});' +
    'addEventListener("unhandledrejection",e=>{e.preventDefault();parent.postMessage("ck:plugin:error","*")});' +
    'addEventListener("load",()=>parent.postMessage("ck:plugin:ready","*"));' +
    '</script>' : ''
  return {
    sandbox: scripted ? 'allow-scripts' : '',
    srcDoc: '<!doctype html><html lang="' + (language.startsWith('zh') ? 'zh' : 'en') +
      '"><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="' + policy +
      '"><meta name="referrer" content="no-referrer"><style>:root{color-scheme:light dark}body{font:14px/1.6 system-ui,sans-serif;overflow-wrap:anywhere;color:CanvasText}</style>' +
      prelude + '</head>' + html,
  }
}
