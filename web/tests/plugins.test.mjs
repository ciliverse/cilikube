import assert from 'node:assert/strict'
import { test } from 'node:test'
import { pluginContext, pluginDocument, pluginTitle } from '../src/lib/plugins.ts'

const plugin = { id: 'sample', name: 'Lab', title: 'Example', titleZh: '示例',
  permissions: ['context:cluster', 'context:resource', 'script:inline'], resources: ['pods'] }
const sample = { resource: 'pods', namespace: 'ns', name: 'test', body: 'private' }

test('plugin context contains only declared, applicable identifiers', () => {
  assert.deepEqual(pluginContext(plugin, 'a', sample), { clusterId: 'a', resource: 'pods', namespace: 'ns', name: 'test' })
  assert.deepEqual(pluginContext(plugin, 'a', { ...sample, resource: 'secrets' }), { clusterId: 'a' })
  assert.deepEqual(pluginContext({ ...plugin, permissions: [] }, 'a', sample), {})
  assert.deepEqual(pluginContext(plugin, '', sample), {})
  assert.equal(pluginTitle(plugin, 'zh-CN'), '示例')
  assert.equal(pluginTitle(plugin, 'en'), 'Example')
})

test('only explicitly declared scripts run in an opaque frame', () => {
  const doc = pluginDocument(plugin, '<p>hello</p>', 'zh', 'a', { ...sample, name: '</script><span>' })
  assert.equal(doc.sandbox, 'allow-scripts')
  assert(!doc.srcDoc.includes('</script><span>') && !doc.srcDoc.includes('private'))
  assert(doc.srcDoc.indexOf('Content-Security-Policy') < doc.srcDoc.indexOf('<script>'))
  for (const mode of [{ legacy: true }, { permissions: [] }]) {
    const result = pluginDocument({ ...plugin, ...mode }, '<p>static</p>', 'en', 'a', sample)
    assert.equal(result.sandbox, '')
    assert(!result.srcDoc.includes('window.cilikube'))
  }
})
