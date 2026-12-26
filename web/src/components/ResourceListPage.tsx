import { hidePreviousResults } from '@/lib/api'
import { ResourceQueryNotice } from '@/components/ResourceQueryNotice'
import { useState, type ReactNode } from 'react'
import { useLocation, useNavigationType } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useBatchSelection } from '@/hooks/useBatchSelection'
import { useResourcePages } from '@/hooks/useResourcePages'
import { useResourceNavigation } from '@/hooks/useResourceNavigation'
import { useResourcePreferences } from '@/hooks/useResourcePreferences'
import { columnLocked, readResourceVisit } from '@/lib/resourceView'
import { ColumnSettings, FavoriteButton, FavoritesSummary } from './ResourceViewControls'
import './resourceList.css'
import { usePodMetricsMap } from '@/hooks/usePodMetricsMap'
import { ResourceFilters, ResourcePager } from './ResourcePageControls'
import { useCluster } from '@/store/cluster'
import { useNamespace } from '@/store/namespace'
import { useAuth } from '@/store/auth'
import { Plus, RefreshCw } from 'lucide-react'
import { Button, EmptyState, PageHeader } from '@/components/ui'
import { HudTable, HudTablePanel, ListPageFrame } from '@/components/HudTableScroll'
import { ResourceCreateModal } from '@/components/ResourceCreateModal'

export type ResourceColumn = {
  key: string
  /** Literal header. Prefer `headerKey` — column arrays are plain data with no `t` in scope. */
  header?: string
  /** i18n key for the header, translated here by the renderer. */
  headerKey?: string
  /** Hover hint — useful for abbreviated headers like %CPU/R */
  title?: string
  /** i18n key for the hover hint. */
  titleKey?: string
  render: (item: any) => ReactNode
}

function ResourceTable({
  title,
  titleKey,
  subtitle,
  subtitleKey,
  resourceKey,
  visitKey,
  account,
  namespaced,
  columns,
  extraAction,
  actions,
  creatable = true,
  pinFirstColumn: _pinFirstColumn = false,
}: {
  title?: string
  /** i18n key for the page title; wins over `title`. */
  titleKey?: string
  subtitle?: string
  /** i18n key for the subtitle; wins over `subtitle`. */
  subtitleKey?: string
  resourceKey: string
  visitKey: string
  account: string
  namespaced?: boolean
  columns: ResourceColumn[] | ((metrics: ReturnType<typeof usePodMetricsMap>) => ResourceColumn[])
  extraAction?: ReactNode
  actions?: (item: any, helpers: { refetch: () => void }) => ReactNode
  /** Show Create YAML button when user can mutate this resource */
  creatable?: boolean
  /** Kept for call-site compatibility; lists always pin Name + scroll wide on mobile */
  pinFirstColumn?: boolean
}) {
  void _pinFirstColumn
  const { t } = useTranslation()
  const { clusterId } = useCluster()
  const { namespace, isAllNamespaces } = useNamespace()
  const { canMutate } = useAuth()
  const [createOpen, setCreateOpen] = useState(false)
  const allowCreate = creatable && canMutate(resourceKey)

  const scope = namespaced ? namespace : ''
  const prefs = useResourcePreferences(account, resourceKey, clusterId, scope)
  const navigationType = useNavigationType()
  const [visit] = useState(() => navigationType === 'POP' ? readResourceVisit(visitKey) : undefined)
  const pages = useResourcePages(resourceKey, clusterId, scope, prefs.favorites, visit)
  const navigation = useResourceNavigation(visitKey, pages, visit)
  const { query, refresh: refetch } = pages
  const hideRows = hidePreviousResults(query.error) || (pages.view.favoritesOnly && query.isError)
  const data = hideRows ? [] : query.data?.items || []
  const showMetrics = resourceKey === 'pods' && ['cpu', 'cpuR', 'cpuL', 'mem', 'memR', 'memL'].some(key => !prefs.hidden.includes(key))
  const metrics = usePodMetricsMap(namespace, showMetrics && data.length > 0, query.data?.budgets ?? {})
  const allColumns = typeof columns === 'function' ? columns(metrics) : columns
  const remaining = query.data?.metadata?.remainingItemCount
  const count = query.isSuccess && pages.page === 1 && (!pages.forward || remaining != null)
    ? data.length + (remaining ?? 0) : undefined
  const podSubtitle = metrics.available ? t('pods.metricsSubtitle')
    : metrics.isLoading || !data.length ? undefined : metrics.message || t('pods.metricsUnavailable')
  const batch = useBatchSelection(resourceKey, data,
    JSON.stringify([pages.filter, pages.page, pages.limit, pages.view.favoritesOnly, query.dataUpdatedAt]),
    !!clusterId && query.isSuccess && !query.isFetching && canMutate(resourceKey), refetch)
  const showCreate = Boolean(clusterId) && allowCreate && !query.isError

  const available: ResourceColumn[] = actions
    ? [
        ...allColumns,
        {
          key: '_actions',
          headerKey: 'common.actions',
          render: (item: any) => actions(item, { refetch: () => void refetch() }),
        },
      ]
    : allColumns
  const locked = (key: string) => columnLocked(key, !!namespaced && isAllNamespaces)
  const cols = available.filter(col => locked(col.key) || !prefs.hidden.includes(col.key))
  const showNamespace = cols.some(col => col.key === 'ns')
  const heading = (col: ResourceColumn) => col.headerKey ? t(col.headerKey) : col.header ?? col.key
  const hint = (col: ResourceColumn) => col.titleKey ? t(col.titleKey) : col.title
  const pageTitle = titleKey ? t(titleKey) : title || ''

  const scopeSubtitle = namespaced
    ? isAllNamespaces
      ? t('common.allNamespaces')
      : // `ns` is reserved by i18next (it selects a translation namespace).
        t('resourceList.namespaceScope', { namespace })
    : t('resourceList.clusterScoped')

  return (
    <ListPageFrame className="resource-list">
      <PageHeader
        title={pageTitle}
        count={count}
        subtitle={subtitleKey ? t(subtitleKey) : subtitle || (showMetrics && podSubtitle) || scopeSubtitle}
        action={
          <>
            {clusterId && <ColumnSettings prefs={prefs} columns={available.map(col => ({
              key: col.key, label: heading(col), locked: locked(col.key), hint: hint(col),
            }))} />}
            {clusterId && (
              <Button
                type="button"
                variant="outline"
                className="h-9 w-9 p-0"
                title={t('common.refresh')}
                aria-label={t('common.refresh')}
                disabled={query.isFetching}
                onClick={() => void refetch()}
              >
                <RefreshCw size={15} className={query.isFetching ? 'animate-spin' : ''} />
              </Button>
            )}
            {batch.button}
            {showCreate ? (
              <Button
                type="button"
                className="resource-create min-h-9 px-3.5 py-1.5 text-[13px]"
                title={t('resourceList.createYaml')} aria-label={t('resourceList.createYaml')}
                onClick={() => setCreateOpen(true)}
              >
                <Plus size={16} />
                <span>{t('resourceList.createYaml')}</span>
              </Button>
            ) : null}
            {extraAction}
          </>
        }
      />

      {clusterId && <ResourceFilters pages={pages} search={navigation.search} onKeyDown={navigation.navigate} />}
      {prefs.failed && <p role="status" className="mb-2 text-xs text-warn">{t('resourceList.storageFailed')}</p>}
      {pages.view.favoritesOnly && query.isSuccess && <FavoritesSummary
        prefs={prefs} count={data.length} scope={[clusterId, pageTitle, scopeSubtitle].join(' · ')} />}
      {pages.expired && <p className="mb-2 text-xs text-warn" role="status">{t('resourceList.expired')}</p>}
      <ResourceQueryNotice query={query} hideStale={hideRows} />
      {!clusterId ? <EmptyState>{t('topology.pickCluster')}</EmptyState> : null}
      {query.isLoading ? <EmptyState>{t('common.loading')}</EmptyState> : null}
      {batch.dialog}
      {createOpen && allowCreate && <ResourceCreateModal
        key={JSON.stringify([clusterId, resourceKey, namespaced !== false && namespace])}
        resource={resourceKey}
        namespaced={namespaced}
        onClose={() => setCreateOpen(false)}
      />}

      <HudTablePanel key={JSON.stringify([pages.page, pages.view.favoritesOnly, pages.filter, pages.limit])} pinFirst wide>
        <HudTable pinFirst wide ref={navigation.table} onKeyDown={navigation.navigate}
          onClickCapture={navigation.remember} aria-label={pageTitle} aria-busy={query.isFetching}>
          <thead>
            <tr>
              {cols.map((col) => (
                <th
                  key={col.key}
                  data-column={col.key} scope="col" title={hint(col)}
                >
                  {col.key === 'name' && batch.checkbox()}
                  {heading(col)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {data.map((item: any, index: number) => (
              <tr
                data-uid={item?.metadata?.uid}
                key={item?.metadata?.uid || item?.metadata?.name || index}
              >
                {cols.map((col) => (
                  <td key={col.key} data-column={col.key}>
                    {col.key === 'name' ? <>
                      <div className="resource-name">
                        {batch.checkbox(item)}
                        <FavoriteButton prefs={prefs} item={item} />
                        {col.render(item)}
                      </div>
                      {showNamespace && <span className="resource-name-namespace" title={item.metadata?.namespace}>
                        {item.metadata?.namespace}
                      </span>}
                    </> : col.render(item)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </HudTable>
        {query.isSuccess && !data.length && (
          <p role="status" className="sticky left-0 w-full px-4 py-6 text-center text-sm text-text-dim">
            {pages.view.favoritesOnly
              ? t(prefs.favorites.length ? 'resourceList.noFavoriteMatch' : 'resourceList.noFavorites')
              : pages.filter.name || pages.filter.labels || pages.page > 1
              ? t('resourceList.noMatch')
              : namespaced
              ? isAllNamespaces
                ? t('resourceList.emptyAll', { resource: resourceKey })
                : t('resourceList.emptyNs', { resource: resourceKey, namespace })
              : t('resourceList.emptyCluster', { resource: resourceKey })}
          </p>
        )}
      </HudTablePanel>
      {clusterId && !pages.view.favoritesOnly && <ResourcePager pages={pages} />}
    </ListPageFrame>
  )
}

// Reset filters, modals and continuation history atomically when the scope changes.
export function ResourceListPage(props: Omit<Parameters<typeof ResourceTable>[0], 'account' | 'visitKey'>) {
  const { clusterId } = useCluster()
  const { namespace } = useNamespace()
  const { user } = useAuth()
  const location = useLocation()
  const account = JSON.stringify([user?.id, user?.username])
  const key = JSON.stringify([location.key, account, props.resourceKey, clusterId, props.namespaced && namespace])
  return <ResourceTable key={key} account={account} visitKey={key} {...props} />
}
