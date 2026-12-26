import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useQueries } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { ArrowUpRight, Boxes, Link2, LoaderCircle, Search } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge, Button, Card, EmptyState, HudSelect, PageHeader } from '@/components/ui'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { useAuth } from '@/store/auth'
import { kinds, searchKinds, searchHits, searchPage, type SearchKind } from '@/lib/globalSearch'

type Scope = { cluster: string; namespace: string; kind: string; q: string; labels: string }

function ClusterResults({ id, title, scope, resources }: {
  id: string; title: string; scope: Scope; resources: SearchKind[]
}) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const [pages, setPages] = useState<Partial<Record<SearchKind, string[]>>>({})
  const queries = useQueries({
    queries: resources.map(resource => {
      const request = {
        clusterId: id, resource, name: scope.q, labels: scope.labels, limit: 100,
        namespace: resource === 'nodes' ? '' : scope.namespace, cursor: pages[resource]?.at(-1),
      }
      return {
        queryKey: ['cluster-search', user?.id ?? user?.username, request],
        queryFn: async ({ signal }: { signal: AbortSignal }) => {
          const page = await searchPage(request, signal)
          return { hits: searchHits(resource, page.items, scope.q), next: page.metadata?.continue }
        },
        retry: false, gcTime: 0,
      }
    }),
  })
  const loading = queries.some(q => q.isFetching)
  const total = queries.reduce((n, q) => n + (q.isError ? 0 : q.data?.hits.length || 0), 0)
  return (
    <Card className="overflow-hidden">
      <h2 className="flex items-center gap-2 bg-mist px-4 py-3 text-sm font-semibold">
        <Boxes size={16} className="shrink-0 text-cyan" />
        <span className="truncate" title={title}>{title}</span>
        {id !== title && <span className="truncate text-xs font-normal text-text-dim" title={id}>{id}</span>}
        {loading && <LoaderCircle size={14} className="shrink-0 animate-spin" aria-label={t('common.loading')} />}
        <span className="ml-auto tabular-nums">{total}{queries.some(q => q.data?.next) ? ' +' : ''}</span>
      </h2>
      {queries.map((q, index) => {
        const kind = resources[index]
        const stack = pages[kind] || []
        const change = (tokens: string[]) => setPages(prev => ({ ...prev, [kind]: tokens }))
        if (q.isError) {
          const code = isAxiosError(q.error) ? q.error.response?.status : undefined
          const reason = code === 410 ? 'expiredSearch' : code === 403 ? 'forbidden' : code === 404 ? 'notFound' :
            code === 504 || code === 408 || (isAxiosError(q.error) && /ECONNABORTED|ETIMEDOUT/.test(q.error.code || '')) ? 'timeout' : 'failed'
          return <div key={kind} role="alert" className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-2 text-xs text-warn">
            <strong>{searchKinds[kind]}</strong>
            <span className="min-w-0 break-all">{code === 400 ? q.error.message : t('resourceList.' + reason)}</span>
            <Button type="button" variant="ghost" className="ml-auto p-1 text-xs" disabled={q.isFetching}
              onClick={() => stack.length ? change([]) : void q.refetch()}>{t('searchPage.retry')}</Button>
          </div>
        }
        const next = q.data?.next
        return <div key={kind}>
          {q.data?.hits.map(hit => (
            <Link key={hit.to} to={hit.to + '?targetCluster=' + encodeURIComponent(id)} target="_blank" rel="noopener noreferrer"
              className="grid grid-cols-[7rem_minmax(0,1fr)_18px] items-center gap-x-3 border-t border-line px-4 py-2.5 text-sm hover:bg-mist sm:grid-cols-[8rem_minmax(0,1fr)_25%_18px]">
              <span><Badge>{hit.kind}</Badge></span>
              <span className="truncate font-semibold text-cyan" title={hit.name}>{hit.name}</span>
              <span className="col-start-2 truncate font-mono text-xs text-text-dim sm:col-start-auto" title={hit.namespace}>{hit.namespace || '—'}</span>
              <ArrowUpRight size={14} className="col-start-3 row-start-1 text-text-dim sm:col-start-4" />
            </Link>
          ))}
          {(stack.length > 0 || next) && <div className="flex items-center justify-end gap-3 border-t border-line px-4 py-2 text-xs">
            <span className="mr-auto">{searchKinds[kind]} · {stack.length + 1}</span>
            <button className="cursor-pointer text-cyan disabled:opacity-40" disabled={!stack.length || q.isFetching}
              onClick={() => change(stack.slice(0, -1))}>{t('resourceList.prev')}</button>
            <button className="cursor-pointer text-cyan disabled:opacity-40" disabled={!next || q.isFetching}
              onClick={() => next && change([...stack, next])}>{t('resourceList.next')}</button>
          </div>}
        </div>
      })}
      {!loading && !total && !queries.some(q => q.isError) && <p className="px-4 py-4 text-sm text-text-dim">{t('searchPage.noMatches')}</p>}
    </Card>
  )
}

function SearchForm({ initial, submit }: { initial: Scope; submit: (scope: Scope) => void }) {
  const { t } = useTranslation()
  const { clusters, activeCluster } = useCluster()
  const { namespaces } = useNamespace()
  const { checkPermission } = useAuth()
  const [form, setForm] = useState(initial)
  const update = (key: keyof Scope, value: string) => setForm(prev => ({ ...prev, [key]: value }))
  return (
    <form className="hud-panel grid min-w-0 grid-cols-2 items-end gap-3 rounded-xl p-3 sm:grid-cols-3 sm:p-4" onSubmit={e => {
      e.preventDefault()
      submit({ ...form, namespace: form.namespace.trim(), q: form.q.trim(), labels: form.labels.trim() })
    }}>
      <div className="min-w-0 space-y-1.5">
        <div className="hud-label">{t('searchPage.cluster')}</div>
        <HudSelect aria-label={t('searchPage.cluster')} value={form.cluster} className="w-full [&>button]:h-10" onChange={v => update('cluster', v)}
          options={[{ value: '*', label: t('searchPage.all') }, ...clusters.map(c => ({ value: c.id || c.name, label: c.name || c.id }))]} />
      </div>
      <div className="min-w-0 space-y-1.5">
        <div className="hud-label">{t('searchPage.kind')}</div>
        <HudSelect aria-label={t('searchPage.kind')} value={form.kind} className="w-full [&>button]:h-10" onChange={v => update('kind', v)}
          options={[{ value: '*', label: t('searchPage.allKinds') },
            ...kinds.filter(k => checkPermission(k, 'read')).map(value => ({ value, label: searchKinds[value] }))]} />
      </div>
      <label className="flex min-w-0 flex-col gap-1.5">
        <span className="hud-label">{t('common.namespace')}</span>
        <input type="search" className="hud-field h-10 w-full" list="namespace-options" value={form.kind === 'nodes' ? '' : form.namespace}
          disabled={form.kind === 'nodes'} placeholder={t(form.kind === 'nodes' ? 'searchPage.nodeScope' : 'common.allNamespaces')}
          onChange={e => update('namespace', e.target.value)} />
        <datalist id="namespace-options">{form.cluster === (activeCluster?.id || activeCluster?.name) && namespaces.map(ns => <option key={ns} value={ns} />)}</datalist>
      </label>
      <label className="flex min-w-0 flex-col gap-1.5">
        <span className="hud-label">{t('searchPage.query')}</span>
        <input autoFocus type="search" className="hud-field h-10 w-full" value={form.q} placeholder={t('searchPage.placeholder')}
          onChange={e => update('q', e.target.value)} />
      </label>
      <label className="flex min-w-0 flex-col gap-1.5">
        <span className="hud-label">{t('searchPage.labels')}</span>
        <input className="hud-field h-10 w-full" value={form.labels} placeholder="app=web,env=prod" spellCheck={false}
          onChange={e => update('labels', e.target.value)} />
      </label>
      <Button type="submit" className="h-10" disabled={!form.q.trim() && !form.labels.trim()}>
        <Search size={16} />{t('common.search')}
      </Button>
    </form>
  )
}

export function GlobalSearchPage() {
  const { t } = useTranslation()
  const { clusters, activeCluster, loading } = useCluster()
  const { namespace } = useNamespace()
  const { checkPermission } = useAuth()
  const [params, setParams] = useSearchParams()
  const [copy, setCopy] = useState('copy')
  const [revision, setRevision] = useState(0)
  const scope = {
    cluster: params.get('cluster') || activeCluster?.id || activeCluster?.name || '',
    namespace: params.get('namespace') ?? namespace,
    kind: params.get('kind') || '*', labels: params.get('labels')?.trim() || '', q: params.get('q')?.trim() || '',
  }
  const targets = clusters.filter(c => scope.cluster === '*' || (c.id || c.name) === scope.cluster)
  const resources = kinds.filter(k => (scope.kind === '*' || k === scope.kind) && checkPermission(k, 'read'))
  const valid = resources.length > 0 && (!scope.namespace || /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(scope.namespace))
  const started = scope.q || scope.labels
  if (loading) return <EmptyState>{t('common.loading')}</EmptyState>
  return (
    <div className="flex w-full min-w-0 flex-col gap-3 pb-16">
      <PageHeader title={t('searchPage.title')} subtitle={t('searchPage.subtitle')}
        action={started && valid && !!targets.length ? <Button variant="outline" type="button" onClick={async () => {
          try {
            await navigator.clipboard.writeText(location.origin + '/search?' + new URLSearchParams(scope))
            setCopy('copied')
          } catch { setCopy('denied') }
        }}><Link2 size={15} />{t('searchPage.' + copy)}</Button> : undefined} />
      <SearchForm key={JSON.stringify(scope)} initial={scope} submit={value => {
        setCopy('copy')
        setRevision(n => n + 1)
        setParams(value)
      }} />
      {!valid ? <p role="alert">{t('searchPage.invalid')}</p> :
        !targets.length ? <p role="alert">{t('searchPage.missing')}</p> :
        !started ? <EmptyState>{t('searchPage.start')}</EmptyState> :
        targets.map(c => <ClusterResults key={JSON.stringify([c.id || c.name, scope, revision])} id={c.id || c.name}
          title={c.name || c.id} resources={resources} scope={scope} />)}
    </div>
  )
}
