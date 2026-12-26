import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { dump, loadAll, JSON_SCHEMA } from 'js-yaml'
import { Link } from 'react-router-dom'
import { changeResource, resourcePath, type Preview } from '@/api/changes'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { useAuth } from '@/store/auth'
import { Button, Input, Modal } from './ui'
import { ChangeTable } from './ChangePreview'

type Manifest = { kind: string; apiVersion: string; metadata: any; spec: any }
const resources: Record<string, string> = { Deployment: 'deployments', Service: 'services', Ingress: 'ingresses' }

function starter(namespace: string): Manifest[] {
  const meta = () => ({ name: '', namespace, labels: { app: '' } })
  return [
    { kind: 'Deployment', apiVersion: 'apps/v1', metadata: meta(), spec: {
      replicas: 1, selector: { matchLabels: { app: '' } },
      template: { metadata: { labels: { app: '' } }, spec: { containers: [{
        name: 'main', image: '', ports: [{ name: 'http', containerPort: 8080 }],
      }] } },
    } },
    { kind: 'Service', apiVersion: 'v1', metadata: meta(), spec: {
      selector: { app: '' }, ports: [{ name: 'http', port: 80, targetPort: 8080 }],
    } },
  ]
}

function ingressFor(service: Manifest): Manifest {
  const { name, namespace } = service.metadata
  return { kind: 'Ingress', apiVersion: 'networking.k8s.io/v1', metadata: { name, namespace, labels: { app: name } },
    spec: { rules: [{ host: '', http: { paths: [{ path: '/', pathType: 'Prefix',
      backend: { service: { name, port: { number: service.spec.ports[0].port } } } }] } }] } }
}

function parseManifests(text: string, namespace: string, invalid: string) {
  try {
    const rows = loadAll(text, null, { schema: JSON_SCHEMA }) as Manifest[]
    const seen = new WeakSet()
    function check(v: unknown, depth: number) {
      if (v && typeof v === 'object') {
        if (depth > 60 || seen.has(v)) throw new Error()
        seen.add(v)
        Object.values(v).forEach(x => check(x, depth + 1))
      }
    }
    check(rows, 0)
    const dep = rows.find(r => r.kind === 'Deployment')
    const svc = rows.find(r => r.kind === 'Service')
    const ing = rows.find(r => r.kind === 'Ingress')
    if (!dep || !svc || rows.length !== (ing ? 3 : 2) ||
      rows.some(r => !r.metadata || r.metadata.namespace !== namespace || r.metadata.name !== dep.metadata.name ||
        r.metadata.uid || r.metadata.resourceVersion || typeof r.metadata.name !== 'string') ||
      !dep.spec.template.spec.containers[0] || !svc.spec.ports[0] ||
      (ing && !ing.spec.rules[0].http.paths[0].backend.service)) throw new Error()
    const pod = dep.spec.template.spec
    const main = pod.containers[0]
    for (const list of [pod.containers, pod.volumes, main.ports, main.volumeMounts, main.env, svc.spec.ports]) {
      if (list !== undefined && (!Array.isArray(list) || list.some(v => !v || typeof v !== 'object' || Array.isArray(v)))) throw new Error()
    }
    for (const v of [dep.spec.selector?.matchLabels, svc.spec.selector, dep.spec.template.metadata?.labels, main.resources,
      main.resources?.limits, main.resources?.requests, main.readinessProbe?.httpGet, main.livenessProbe?.httpGet]) {
      if (v !== undefined && (!v || typeof v !== 'object' || Array.isArray(v))) throw new Error()
    }
    return ing ? [dep, svc, ing] : [dep, svc]
  } catch { throw new Error(invalid) }
}

export function ApplicationWizard({ close }: { close: () => void }) {
  const { t } = useTranslation()
  const { clusterId, activeCluster } = useCluster()
  const { namespace, namespaces } = useNamespace()
  const { canMutate } = useAuth()
  const cache = useQueryClient()
  const [docs, setDocs] = useState(() => starter(namespace || 'default'))
  const [yaml, setYaml] = useState<string>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [review, setReview] = useState<Preview[]>()
  const [created, setCreated] = useState<string[]>([])
  const [attempted, setAttempted] = useState(false)
  const [dep, svc, ing] = docs
  const { name, namespace: ns } = dep.metadata
  const pod = dep.spec.template.spec
  const main = pod.containers[0]
  const port = main.ports?.[0]?.containerPort
  const servicePort = svc.spec.ports[0]
  const backend = ing?.spec.rules[0].http.paths[0].backend.service
  const volume = main.volumeMounts?.find((v: any) => v.name === 'scratch')
  // Retain the complete parsed tree. Form controls edit only their own leaves.
  function edit(change: () => void) {
    change()
    setDocs([...docs])
    setError('')
  }
  function field(label: string, value: string | number | undefined, update: (value: string) => void, placeholder = '') {
    return <label key={label} className="grid min-w-0 gap-1 text-xs text-text-dim">{label}
      <Input value={value ?? ''} placeholder={placeholder} onChange={e => edit(() => update(e.target.value))} />
    </label>
  }
  function read() {
    return yaml === undefined ? docs : parseManifests(yaml, ns, t('delivery.invalid'))
  }
  function switchMode() {
    try {
      if (yaml === undefined) setYaml(docs.map(r => dump(r, { noRefs: true, lineWidth: 120 })).join('---\n'))
      else { setDocs(read()); setYaml(undefined) }
      setError('')
    } catch (e) { setError((e as Error).message) }
  }
  async function submit() {
    if (busy || attempted) return
    const dry = !review
    let kind = ''
    setBusy(true)
    setError('')
    try {
      const rows = read()
      if (!rows[0].metadata.name || !rows[0].spec.template.spec.containers[0].image ||
        rows.some(r => !canMutate(resources[r.kind])) || (rows[2] && !rows[2].spec.rules[0].host)) throw new Error(t('delivery.required'))
      const results: Preview[] = []
      if (!dry) setAttempted(true)
      for (const row of rows) {
        kind = row.kind
        const result = await changeResource<Preview>(clusterId, resourcePath(resources[kind], ns), 'post', row, dry)
        if (dry) results.push(result)
        else {
          setCreated(old => [...old, kind])
          void cache.invalidateQueries({ queryKey: [resources[kind]] })
        }
      }
      if (dry) { setDocs(rows); setYaml(undefined); setReview(results) }
    } catch (e) {
      setError([kind, (e as Error).message, !dry && t('delivery.partial')].filter(Boolean).join(' · '))
    } finally {
      if (!dry) void cache.invalidateQueries({ queryKey: ['applications'] })
      setBusy(false)
    }
  }
  return <Modal open wide title={t('delivery.create')} subtitle={[activeCluster?.name || clusterId, ns, name].filter(Boolean).join(' / ')}
    onClose={() => { if (!busy) close() }}>
    <div className="space-y-4 p-4 sm:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm font-medium">{review ? t('delivery.checked') : docs.map(r => r.kind).join(' + ')}</p>
        {!review && <Button variant="outline" disabled={busy} onClick={switchMode}>{yaml === undefined ? 'YAML' : t('delivery.form')}</Button>}
      </div>
      {review ? review.map((result, i) => <details key={docs[i].kind} open={i === 0} className="rounded-lg border border-line p-3">
        <summary className="cursor-pointer text-sm">{docs[i].kind} / {name} · {result.changes.length} {created.includes(docs[i].kind) && '✓ ' + t('delivery.created')}</summary>
        {result.truncated && <p className="text-warn">{t('release.tooMany')}</p>}
        <ChangeTable rows={result.changes} headers={[t('yamlEdit.live'), t('yamlEdit.draft'), t('release.admitted')]} />
      </details>) : yaml !== undefined ?
        <textarea aria-label="YAML" disabled={busy} className="term-surface h-[50vh] w-full p-4 font-mono text-xs" spellCheck={false}
          value={yaml} onChange={e => setYaml(e.target.value)} /> :
        <fieldset disabled={busy} className="grid min-w-0 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {field(t('common.name'), name, v => {
            for (const r of docs) {
              r.metadata.name = v
              if (r.metadata.labels?.app === name) r.metadata.labels.app = v
            }
            for (const labels of [dep.spec.selector?.matchLabels, dep.spec.template.metadata?.labels, svc.spec.selector]) {
              if (labels?.app === name) labels.app = v
            }
            if (backend?.name === name) backend.name = v
          }, 'orders')}
          <label className="grid gap-1 text-xs text-text-dim">{t('common.namespace')}
            <select className="hud-field w-full" value={ns} disabled={!!namespace} onChange={e => edit(() => docs.forEach(r => { r.metadata.namespace = e.target.value }))}>
              {[...new Set([ns, ...namespaces])].filter(Boolean).map(n => <option key={n}>{n}</option>)}
            </select>
          </label>
          {field(t('delivery.image'), main.image, v => { main.image = v }, 'registry.example.com/orders:1.0')}
          {field(t('applications.replicas'), dep.spec.replicas, v => { dep.spec.replicas = v ? Number(v) : undefined })}
          {field(t('delivery.port'), port, v => {
            main.ports ??= []
            main.ports[0] ??= {}
            main.ports[0].containerPort = Number(v)
            if (servicePort.targetPort === port) servicePort.targetPort = Number(v)
            for (const p of [main.readinessProbe, main.livenessProbe]) if (p?.httpGet && p.httpGet.port === port) p.httpGet.port = Number(v)
          })}
          {field(t('delivery.servicePort'), servicePort.port, v => {
            if (backend?.port?.number === servicePort.port) backend.port.number = Number(v)
            servicePort.port = Number(v)
          })}
          <h3 className="col-span-full border-t border-line pt-3 text-sm font-semibold">{t('delivery.runtime')}</h3>
          {['requests','limits'].flatMap(group => ['cpu','memory'].map(key =>
            field(t('delivery.' + group) + ' · ' + (key === 'cpu' ? 'CPU' : t('release.memory')), main.resources?.[group]?.[key], v => {
              main.resources ??= {}
              main.resources[group] ??= {}
              if (v) main.resources[group][key] = v
              else delete main.resources[group][key]
            }, key === 'cpu' ? '100m' : '128Mi')))}
          {['readinessProbe','livenessProbe'].map(key => main[key] && !main[key].httpGet ? <p key={key}>{key} · YAML</p> :
            field(t('delivery.' + key), main[key]?.httpGet?.path, v => {
              if (!v) delete main[key]
              else { main[key] ??= { httpGet: { port: port || 8080 } }; main[key].httpGet.path = v }
            }, '/healthz'))}
          {(!pod.volumes?.some((v: any) => v.name === 'scratch') || (volume && pod.volumes?.some((v: any) => v.name === 'scratch' && v.emptyDir))) &&
            field(t('delivery.mount'), volume?.mountPath, v => {
              if (volume && v) volume.mountPath = v
              else if (v) {
                pod.volumes = [...(pod.volumes || []), { name: 'scratch', emptyDir: {} }]
                main.volumeMounts = [...(main.volumeMounts || []), { name: 'scratch', mountPath: v }]
              } else {
                pod.volumes = pod.volumes?.filter((m: any) => m.name !== 'scratch')
                main.volumeMounts = main.volumeMounts?.filter((m: any) => m !== volume)
              }
            }, '/tmp/data')}
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={!!ing} disabled={!canMutate('ingresses')} onChange={() => setDocs(ing ? [dep,svc] : [dep,svc,ingressFor(svc)])} />
            {t('delivery.ingress')}
          </label>
          {ing && field(t('delivery.host'), ing.spec.rules[0].host, v => { ing.spec.rules[0].host = v }, 'app.example.org')}
          <div className="col-span-full flex flex-wrap items-center justify-between border-t border-line pt-3">
            <h3 className="text-sm font-semibold">{t('delivery.env')}</h3>
            <Button variant="outline" onClick={() => edit(() => { main.env = [...(main.env || []), { name: '', value: '' }] })}>+ {t('delivery.env')}</Button>
          </div>
          {main.env?.map((v: any, i: number) => <div key={i} className="col-span-full flex flex-wrap items-end gap-2">
            {field(t('common.name'), v.name, x => { v.name = x })}
            {v.valueFrom ? 'valueFrom · YAML' : field(t('delivery.value'), v.value, x => { v.value = x })}
            <Button variant="ghost" onClick={() => edit(() => main.env.splice(i, 1))}>{t('common.delete')}</Button>
          </div>)}
        </fieldset>}
      {error && <p role="alert" className="break-all text-sm text-danger">{error}</p>}
      <div className="flex flex-wrap items-center justify-end gap-3">
        {review && !attempted && <Button variant="ghost" disabled={busy} onClick={() => setReview(undefined)}>{t('common.back')}</Button>}
        {attempted && !busy ? <>
          {created.length === docs.length && <Link className="text-cyan" to={'/applications/' + ns + '/' + name}>{t('delivery.open')} →</Link>}
          <Button onClick={close}>{t('common.close')}</Button>
        </> : <Button disabled={busy || !!review?.some(r => r.truncated)} onClick={() => void submit()}>
          {busy ? t('common.loading') : review ? t('delivery.confirm') : t('delivery.previewAll')}
        </Button>}
      </div>
    </div>
  </Modal>
}
