// Run from any directory. Only --write edits files, after all patterns match.
import { readFileSync, writeFileSync } from 'node:fs'

const args = process.argv.slice(2)
if (args.length > 1 || (args.length && args[0] !== '--write')) throw new Error('Usage: node scripts/version.mjs [--write]')
const root = new URL('../', import.meta.url)
const read = file => readFileSync(new URL(file, root), 'utf8')
const version = read('VERSION').trim()
if (!/^\d+\.\d+\.\d+(?:-[\w.-]+)?$/.test(version)) throw new Error('Expected VERSION to contain X.Y.Z without v')

const changes = new Map()
function sync(file, pattern, count = 1) {
  const original = changes.get(file) ?? read(file)
  const matches = [...original.matchAll(pattern)]
  if (matches.length !== count) throw new Error(file + ' has an unexpected number of version fields')
  const updated = original.replace(pattern, (_, prefix) => prefix + version)
  if (updated !== original) changes.set(file, updated)
}

for (const pkg of ['web', 'desktop']) sync(pkg + '/package.json', /^(  "version": ")[^"]+/gm)
sync('api/v1/openapi.yaml', /^(  version: )[\w.-]+/gm)
sync('deployments/helm/cilikube/Chart.yaml', /^((?:version|appVersion): "?)[\w.-]+/gm, 2)
sync('deployments/helm/cilikube/values.yaml', /^(    tag: v)[\w.-]+/gm, 2)
sync('deployments/helm/cilikube/values-dev.yaml', /^(    tag: v)[\w.-]+/gm)
for (const file of ['README.md', 'README.zh-CN.md']) {
  sync(file, /([Ss]ource[- ]v)\d+\.\d+\.\d+(?:-[\w.-]+)?(?=-blue\?|")/g, 2)
}
const image = /^( +image: ghcr\.io\/ciliverse\/cilikube(?:-web)?:v)[\w.-]+/gm
sync('docker-compose.yaml', image, 2)
sync('docker-compose.prod.yaml', image, 2)
sync('deployments/docker/compose.yaml', image, 2)
for (const service of ['backend', 'frontend']) sync('deployments/kubernetes/deployment-' + service + '.yaml', image)

if (args.includes('--write')) {
  for (const [file, text] of changes) writeFileSync(new URL(file, root), text)
} else if (changes.size) {
  console.error('Version mismatch in', [...changes.keys()].join(', '), '\nRun node scripts/version.mjs --write')
  process.exit(1)
}
console.log('CiliKube v' + version + ' versions match')
